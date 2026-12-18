package daemon

import (
	"bytes"
	"fmt"
	"github.com/dovholuknf/atrium/internal/base/oslog"
	"github.com/dovholuknf/atrium/internal/daemon/cycle"
	"github.com/dovholuknf/atrium/internal/daemon/roomconf"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aymanbagabas/go-pty"
	"github.com/dovholuknf/atrium/internal/api"
	"github.com/dovholuknf/atrium/internal/base/inputlag"
	"github.com/dovholuknf/atrium/internal/base/userenv"
	"github.com/dovholuknf/atrium/internal/daemon/screen"
	"github.com/dovholuknf/atrium/internal/small"
	"github.com/dovholuknf/atrium/internal/store"
)

// A supervised runner is one atrium owns: spawned under a pseudo terminal,
// with its output captured and its process id known.
//
// Owning the process is one change with four payoffs. Terminate works, because
// there is a real pid to signal. The liveness reaper works, because it has a
// pid to ask the operating system about. Attach becomes possible, because the
// output exists. And shutdown can wait for the runner, because atrium is its
// parent.
//
// The trade against window mode is real and runs the other way: a window mode
// runner outlives atrium entirely, while a supervised one dies with it. Neither
// is strictly better, which is why launch mode is a per harness setting rather
// than a migration.

// How much recent output is kept per runner is a SETTING, and it lives in
// `internal/api/scrollback.go` next to the browser's half of the same
// question. Read here at spawn, so a change applies to the next runner started.
//
// It is still not a transcript. The durable record of what happened is the
// event log, and writing every byte a runner emits to SQLite would grow
// without bound to buy very little.

// RETAINED OUTPUT IS ONLY MEANINGFUL AT THE WIDTH IT WAS WRITTEN AT.
//
// A terminal user interface does not emit text and leave the wrapping to
// whoever reads it. It asks how wide the terminal is and then composes for
// that number: hard line breaks at the column it was told, boxes drawn to it,
// and absolute cursor moves to a row and column it has worked out itself.
// Those bytes go into the ring exactly as sent.
//
// Replay them into a wider grid and they do not come out merely ragged. The
// hard breaks land a third of the way across a two hundred column window, and
// the absolute moves put the next paragraph on top of the last one. That is
// the unreadable attach: sixty column text in a two hundred column window,
// diffs overlapping themselves, and two thirds of the screen empty.
//
// So the width is recorded WITH the bytes. Every change of the agreed size
// leaves a mark at the stream position where it took effect.
//
// The marks DESCRIBE the output, they do not gate it. An attaching viewer is
// given everything retained and told which widths are in it, because misplaced
// text can still be read and an empty pane cannot. See `Replay`, which carries
// the two versions of this that withheld history instead.
//
// COLUMNS DECIDE HOW THE BYTES WERE COMPOSED, and rows decide what became
// history.
//
// This used to record columns alone, on the reasoning that a height mismatch
// only moves a repaint up or down and the runner's next draw puts it right.
// That is true of a terminal, which is being redrawn by a live program, and
// false of a REPLAY, which is being reconstructed by a screen model that has
// to decide when a row scrolled off the top. Guess the height too tall and
// rows that should have gone to history stay on the grid, where the next
// repaint overwrites them and they are gone. Measured against a native capture
// of the same session, that cost more real content than not modelling the
// screen at all.
//
// So rows ride along. They are not used for wrapping and never will be: a mark
// is still laid on a column change, and a height that changes on its own is
// recorded without splitting the run, because it does not change how a single
// byte was composed.

// widthMark is where the terminal became this size, in stream position.
type widthMark struct {
	at   int64
	cols int
	rows int
}

// ringBuffer keeps the last N bytes written to it, and the widths they were
// written at.
//
// N IS A CEILING, NOT AN ALLOCATION. The buffer used to be `make([]byte, N)` at
// spawn, and N is the scrollback setting, which the live room had at 512MB. So
// every runner and every shell committed half a gigabyte the moment it
// started, whether it went on to print a megabyte or a prompt: 26 cards
// reopening after a restart came to 13GB of private memory for about 190MB of
// actual scrollback, and a heap profile of a throwaway room put all of it in
// `newRingSized`. Now the slice grows as output arrives, doubling, and only
// wraps once it has reached N. What a ring costs is what it holds, give or
// take one doubling.
type ringBuffer struct {
	mu sync.Mutex
	// data is the bytes held. Shorter than max until the output has filled
	// it, and exactly max from the moment it first wraps, which is what
	// `full` means.
	data []byte
	max  int
	full bool
	at   int
	// written counts every byte ever handed to Write, including bytes long
	// since overwritten. A stream position stays meaningful after the buffer
	// has wrapped over what it names, which a ring index does not.
	written int64
	// marks is every width this output was composed at, oldest first, and is
	// never empty: a buffer starts at the size its terminal was opened with.
	marks []widthMark
	// modes is the input modes over everything ever written, which outlives the bytes that set them.
	modes screen.ModeTrack
}

// InputModes is what turns the terminal's input modes back on after a replay.
func (r *ringBuffer) InputModes() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.modes.On()
}

// newRing starts a buffer at a width, with the default height. Every caller
// that does not know the height, which is every test and anything that only
// ever cared about wrapping.
func newRing(size, cols int) *ringBuffer { return newRingSized(size, cols, 0) }

func newRingSized(size, cols, rows int) *ringBuffer {
	if rows <= 0 {
		rows = screen.ScreenRows
	}
	if size < 0 {
		size = 0
	}
	return &ringBuffer{
		max:   size,
		marks: []widthMark{{at: 0, cols: cols, rows: rows}},
	}
}

// ringFloor is the smallest slice a ring allocates, so a session that prints a
// line at a time does not reallocate on every one of its first few hundred.
const ringFloor = 64 << 10

// reserve makes room for the unwrapped buffer to reach `need` bytes.
//
// Callers hold the lock, and only call it before the buffer has wrapped, so
// everything held is `data[:at]` and a plain copy keeps it in order.
//
// STRICTLY MORE than `need` until the ceiling, never equal to it. Write wraps
// when `at` reaches the end of the slice, and a slice that ended exactly where
// a write did would wrap a buffer that had not yet reached its size.
func (r *ringBuffer) reserve(need int) {
	if need < len(r.data) || len(r.data) >= r.max {
		return
	}
	grown := max(2*len(r.data), need+1, ringFloor)
	var data []byte
	if grown <= r.max {
		data = make([]byte, grown)
	} else {
		data = make([]byte, r.max)
	}
	copy(data, r.data[:r.at])
	r.data = data
}

func (r *ringBuffer) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := len(p)
	r.written += int64(n)
	r.modes.Feed(p)
	defer r.forgetOldMarks()
	// A write larger than the whole buffer keeps only its tail.
	if n >= r.max {
		if len(r.data) < r.max {
			r.data = make([]byte, r.max)
		}
		copy(r.data, p[n-r.max:])
		r.at, r.full = 0, true
		return n, nil
	}
	if !r.full {
		r.reserve(r.at + n)
	}
	first := copy(r.data[r.at:], p)
	if first < n {
		copy(r.data, p[first:])
		r.full = true
	}
	r.at += n
	if r.at >= len(r.data) {
		r.at -= len(r.data)
		r.full = true
	}
	return n, nil
}

// SetWidth records that everything written from here on was composed for a
// terminal this many columns wide.
//
// A repeat of the width already in force is not a mark. Two viewers agreeing
// on eighty columns must not split the run of output they can both read.
func (r *ringBuffer) SetWidth(cols int) { r.SetSize(cols, 0) }

// SetSize records the size everything written from here on was composed at.
//
// A HEIGHT CHANGE LAYS A MARK TOO. It used to be written over the mark in
// force, on the reasoning that the bytes before it were still one run at one
// width. They are, but the height decides what a replay files into history, and
// overwriting it replayed a session gwt opened at thirty rows as if it had been
// drawn at sixty: one screen survived. The merge rule below still holds for
// height, so a size that changes and changes back with nothing written in
// between leaves no mark.
//
// Zero rows means the caller does not know, which is every caller written
// before rows were recorded. The height already on the mark stands.
func (r *ringBuffer) SetSize(cols, rows int) {
	if cols <= 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if rows <= 0 {
		rows = r.marks[len(r.marks)-1].rows
	}
	if last := r.marks[len(r.marks)-1]; last.cols == cols && last.rows == rows {
		return
	}

	// A WIDTH NOTHING WAS WRITTEN AT DESCRIBES NOTHING, so it is not a mark.
	//
	// This cost an hour of somebody's scrollback. Popping a window out and
	// closing it again changes the agreed size twice in a moment, because the
	// smallest attached viewer decides. If no output arrived in between, the
	// buffer went from two hundred columns to eighty and back to two hundred
	// with every byte still composed for two hundred, and a mark at each step
	// cut the replay to whatever came after the last one. The operator
	// reattached to an hour-old session and found one page.
	//
	// So a mark laid at the position the previous one sits at REPLACES it, and
	// if that makes the last two agree they merge, which puts the earlier run
	// back. Nothing is guessed: the bytes before that position really were
	// composed at the width now in force.
	if last := len(r.marks) - 1; r.marks[last].at == r.written {
		if last == 0 {
			// Nothing retained was written at the old size.
			r.marks[0].cols, r.marks[0].rows = cols, rows
			return
		}
		r.marks = r.marks[:last]
		if prev := r.marks[len(r.marks)-1]; prev.cols == cols && prev.rows == rows {
			return
		}
	}
	r.marks = append(r.marks, widthMark{at: r.written, cols: cols, rows: rows})
	r.forgetOldMarks()
}

// forgetOldMarks drops marks the buffer has wrapped past.
//
// Bounded on purpose. A session resized a thousand times over a day would
// otherwise carry a thousand marks describing bytes that are long gone. The
// mark covering the oldest retained byte is kept whatever its position, since
// it is the one that says what that byte was composed for.
func (r *ringBuffer) forgetOldMarks() {
	start := r.retainedStart()
	keep := 0
	for i, m := range r.marks {
		if m.at <= start {
			keep = i
		}
	}
	if keep > 0 {
		r.marks = append(r.marks[:0], r.marks[keep:]...)
	}
}

// retained is how many bytes are actually held.
func (r *ringBuffer) retained() int {
	if r.full {
		return len(r.data)
	}
	return r.at
}

// retainedStart is the stream position of the oldest byte still held.
func (r *ringBuffer) retainedStart() int64 { return r.written - int64(r.retained()) }

// Grow makes the buffer bigger, keeping everything it holds.
//
// GROWING ONLY, and that asymmetry is the whole reason this can exist. The
// size was read once at spawn, with the note that resizing a live ring means
// either dropping what it holds or copying it under the lock. Half of that is
// true: SHRINKING has to throw bytes away and is refused here. Growing copies
// the retained run into a bigger slice in order, keeps every width mark, and
// loses nothing.
//
// It is not free, and it does not need to be. It runs when somebody raises the
// setting and on the first attach after that, which is a person clicking a
// button rather than anything on the output path. The alternative was
// "restart the daemon for this to take effect", said to somebody who raised
// the limit BECAUSE they had just lost scrollback, and whose restart would
// then cost them the buffer they were trying to keep.
//
// IT RAISES THE CEILING AND ALLOCATES NOTHING NEW for a buffer that has not
// wrapped, which is most of them. One that has wrapped is put back in order
// at the size it already was, and grows from there as output arrives, the
// same as a buffer that never wrapped.
func (r *ringBuffer) Grow(size int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if size <= r.max {
		return
	}
	r.max = size
	if !r.full {
		return
	}
	// THE RAW RETAINED BYTES, not what `from` returns. `from` trims to a line
	// start so a snapshot never begins mid escape, and dropping those bytes
	// here would shift `retainedStart` without shifting the width marks
	// expressed against it. What goes in is byte for byte what was held.
	data := make([]byte, len(r.data))
	n := copy(data, r.data[r.at:])
	n += copy(data[n:], r.data[:r.at])
	r.data = data
	r.at = n
	r.full = false
	// `written` is not touched. It is a stream position that the marks are
	// expressed in, and moving it would invalidate every one of them. What
	// changes is how far back `retainedStart` reaches, which is exactly the
	// point.
}

// CurrentWidth is the width output is being composed at right now.
//
// The ring is asked rather than the viewports, because it is the same answer
// from the same place the bytes were filed under. A session everybody has
// detached from keeps the last size it was given, which no set of attached
// viewports can say.
func (r *ringBuffer) CurrentWidth() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.marks[len(r.marks)-1].cols
}

// CurrentSize is the width AND height output is being composed at right now.
//
// The change-guard in `setViewport` needs both, because a shorter viewer moves
// the pty the same way a narrower one does and must be recognised as a no-op
// when nothing changed. Read from the same last mark as `CurrentWidth`.
func (r *ringBuffer) CurrentSize() (cols, rows int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	m := r.marks[len(r.marks)-1]
	return m.cols, m.rows
}

// Snapshot returns the retained output, oldest first, whatever width it was
// composed at.
//
// NOTHING OUTSIDE A TEST CALLS THIS, and it is worth saying why rather than
// deleting it. It used to be how a runner's last words were read, and doing
// that meant copying the whole ring to find twelve lines. That caller takes
// `Tail` now, and an attaching viewer takes `Replay`, which says what the
// bytes were drawn for.
//
// Kept because "everything retained, unconditionally" is the plainest
// statement of what the buffer holds, and both of the others are checked
// against it.
func (r *ringBuffer) Snapshot() []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.from(r.retainedStart())
}

// Tail returns at most the last n bytes held, oldest first.
//
// FOR READING, NOT FOR REPLAYING. The caller is a message with its escape
// sequences stripped out, so none of the width machinery applies and none of
// it is consulted.
//
// It exists because asking for the whole ring to read twelve lines is not a
// rounding error at this size. `Snapshot` copies everything retained, and
// `lastOutput` then makes a string of it, hands that to a regexp that builds
// another, and splits that. With the scrollback setting at its ceiling the
// peak cost of finding out why a runner exited was over a gigabyte of
// allocation, paid on every exit, and Go returns a heap grown that far to the
// operating system lazily. A resident set far above anything the process held
// is what that looks like from outside.
//
// Clamped to the oldest byte still held, exactly as `Snapshot` is, so a ring
// that has wrapped can never hand back bytes that were overwritten.
func (r *ringBuffer) Tail(n int) []byte {
	if n <= 0 {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	pos := r.written - int64(n)
	if start := r.retainedStart(); pos < start {
		pos = start
	}
	return r.from(pos)
}

// Replay returns everything retained, oldest first, and every width it was
// composed at.
//
// ALL OF IT, and the width marks now DESCRIBE the output instead of gating it.
// That reverses the rule this buffer was built around, so the reasoning is
// worth having in full.
//
// The hazard is real and has not changed. A terminal user interface asks how
// wide the terminal is and composes for that number: hard breaks at the column
// it was told, boxes drawn to it, absolute cursor moves to positions it worked
// out itself. Replay those bytes into a wider grid and the breaks land a third
// of the way across and paragraphs sit on top of each other.
//
// Two attempts to protect the reader from that both made things worse:
//
//   - **Only the run composed at the current width.** Every resize lays a mark
//     before the pty is told, so an attach at a new size asked for a run zero
//     bytes old and got nil. Dragging a window edge emptied an hour of
//     scrollback.
//   - **Then: the trailing run, whatever it was drawn for.** Better, and still
//     wrong, because a run ENDS AT EVERY MARK. A session resized twice hands
//     back only what it has drawn since the second resize, which for a quiet
//     agent is a couple of screens out of sixteen megabytes. The operator's
//     words were "scrollback is not fixed", and they were right.
//
// What both share is deciding on the reader's behalf that imperfect output is
// worth less than no output. It is not. Misplaced text can be read, scrolled
// past, and searched. An empty pane cannot. So everything held is handed over,
// the widths come with it, and the caller says what the reader is looking at.
//
// The widths are returned oldest first with consecutive repeats collapsed. A
// mark sitting at the write position describes output nobody has produced yet
// and is left out, which is the same rule `SetWidth` applies when it merges
// one.
// `wrapped` is whether this is the start of the stream or the point the buffer
// began overwriting itself. THE READER HAS TO BE ABLE TO TELL. A scrollback
// that stops is either all there was or the buffer's own limit, and those two
// call for completely different reactions: one is nothing to do about, the
// other is a number in the settings. Somebody who cannot tell them apart reads
// every short history as the limit and every long one as luck.
func (r *ringBuffer) Replay() (out []byte, widths []int, wrapped bool) {
	out, widths, _, wrapped = r.ReplaySized()
	return out, widths, wrapped
}

// ReplaySized is Replay plus the height of the run these bytes end on.
//
// THE LAST HEIGHT, not a list of them. A reader of widths only needs the
// widths. A caller building a grid to replay into needs every height at the
// byte it took effect, and gets them from `ReplayCuts`.
func (r *ringBuffer) ReplaySized() (out []byte, widths []int, rows int, wrapped bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	start := r.retainedStart()
	// UNCOLLAPSED. `collapseRedraws` used to run here, on everything, which
	// meant the flattener's pre-filter was applied to output the flattener was
	// not going to render. It has no grid and reads a wrapped row's `\r` as a
	// frame boundary, so it deleted whole lines from the middle of paragraphs
	// before any renderer got a look. The flattener still asks for it, at the
	// one call site that needs it.
	out = r.from(start)
	if len(out) == 0 {
		return nil, nil, 0, false
	}
	for _, m := range r.marks {
		if m.at >= r.written {
			continue
		}
		if len(widths) > 0 && widths[len(widths)-1] == m.cols {
			continue
		}
		widths = append(widths, m.cols)
	}
	if len(widths) == 0 {
		// Every mark sits at the end, so nothing describes these bytes but the
		// width in force. Which is the width they were drawn at.
		widths = []int{r.marks[len(r.marks)-1].cols}
	}
	return out, widths, r.marks[len(r.marks)-1].rows, start > 0
}

// ReplayCuts is ReplaySized with each width placed in the bytes: `cuts[0]` is
// the width `out` starts at, and each later cut is where it changed.
//
// The same rule as the widths list: a mark at the write position describes
// nothing yet and is left out.
func (r *ringBuffer) ReplayCuts() (out []byte, cuts []screen.SizeCut, rows int, wrapped bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.replayCutsLocked()
}

func (r *ringBuffer) replayCutsLocked() (out []byte, cuts []screen.SizeCut, rows int, wrapped bool) {
	start := r.retainedStart()
	out = r.from(start)
	if len(out) == 0 {
		return nil, nil, 0, false
	}
	// `from` can trim to a line start, so the bytes begin here and not at
	// `start`.
	base := r.written - int64(len(out))
	cuts = []screen.SizeCut{{At: 0, Cols: r.marks[0].cols, Rows: r.marks[0].rows}}
	for _, m := range r.marks {
		if m.at >= r.written {
			break
		}
		at := 0
		if m.at > base {
			at = int(m.at - base)
		}
		last := &cuts[len(cuts)-1]
		switch {
		case last.Cols == m.cols && last.Rows == m.rows:
		case last.At == at:
			last.Cols, last.Rows = m.cols, m.rows
		default:
			cuts = append(cuts, screen.SizeCut{At: at, Cols: m.cols, Rows: m.rows})
		}
	}
	return out, cuts, r.marks[len(r.marks)-1].rows, start > 0
}

// from returns the retained bytes at and after a stream position, oldest
// first, trimmed to somewhere it is safe to start reading.
//
// Callers hold the lock.
func (r *ringBuffer) from(pos int64) []byte {
	start := r.retainedStart()
	if pos < start {
		pos = start
	}
	n := int(r.written - pos)
	if n <= 0 || len(r.data) == 0 {
		return nil
	}
	out := make([]byte, 0, n)
	// The oldest retained byte sits at `at` once the buffer has wrapped, and
	// at zero before that.
	begin := r.at
	if !r.full {
		begin = 0
	}
	begin = (begin + int(pos-start)) % len(r.data)
	if begin+n <= len(r.data) {
		out = append(out, r.data[begin:begin+n]...)
	} else {
		out = append(out, r.data[begin:]...)
		out = append(out, r.data[:n-(len(r.data)-begin)]...)
	}
	if pos == 0 {
		// The true start of the stream. Nothing was cut, so nothing is partial.
		return out
	}
	return fromLineStart(out)
}

// fromLineStart drops everything before the first line ending.
//
// A SNAPSHOT CAN BEGIN ANYWHERE. The write cursor is a byte offset with no
// idea what is at it, and a mark lands between two writes of a pty read that
// is itself an arbitrary 8KB of a stream. Either can fall halfway through an
// escape sequence or halfway through a multi byte rune.
//
// Both are worse than losing text. A severed escape has its introducer eaten,
// so its tail arrives as printable characters: `[2;34H` typed onto the screen.
// A severed rune renders as a replacement character and, worse, can eat the
// bytes after it.
//
// Fixed here rather than in Write, because Write has to keep taking bytes as
// fast as the runner produces them and cannot afford to parse them. LOSING A
// LINE BEATS SHIPPING A BROKEN ESCAPE.
//
// A line feed is the boundary because it cannot appear inside either: escape
// sequence parameter and intermediate bytes are 0x20 to 0x3F, final bytes are
// 0x40 to 0x7E, and every byte of a multi byte rune has its top bit set. The
// exception is an operating system command carrying a newline inside a window
// title, which no runner here sends.
//
// Nothing at all when there is no line ending in the whole snapshot. That is
// megabytes of one redrawing line, which has no safe starting point in it and
// is about to be redrawn again anyway.
func fromLineStart(b []byte) []byte {
	for i, c := range b {
		if c == '\n' {
			return b[i+1:]
		}
	}
	return nil
}

// runner is one live supervised process.
type runner struct {
	// stuckAfter overrides defaultStuckAfter, for a test.
	stuckAfter time.Duration

	// leaving is set when atrium types the exit itself (windDown). A SessionEnd
	// after it is atrium's doing, never a person typing /exit.
	leaving atomic.Bool

	// cause is why atrium ended this runner, set before the wind-down starts so the exit that follows carries
	// it. The first cause wins. Empty means nobody asked: the session died or quit on its own.
	causeMu        sync.Mutex
	cause, causeBy string

	taskID string
	// runID names this one start, and is what an exit is filed against. Empty
	// for a runner built without a start, which is only a test. See ptyrun.go in
	// the store.
	runID string
	// t is the terminal, reached through tm() and never used directly. pty and
	// cmd are the in-process terminal's parts: spawn sets them, and a test that
	// wants a fake terminal sets pty. See term.go.
	t        term
	termOnce sync.Once
	pty      pty.Pty
	cmd      *pty.Cmd
	// pid is the process atrium started. announced is the pid its own session
	// hook first reported, which differs from pid when the harness is a shim
	// that starts the real runner. See ownsSession.
	pid       int
	announced atomic.Int64
	// started separates "fell over on startup" from "finished". The first gets
	// its last output put on the card.
	started time.Time
	// resumed is set when this was launched with a harness's resume arguments.
	//
	// A resume id goes stale: the conversation is archived, or the runner's own
	// history is cleared, or the id belongs to a directory that has moved. The
	// runner then exits within a second saying so, which reaches the board as
	// a dead card and a terminal that never appeared. Knowing the launch asked
	// for a resume is what lets that be retried as a fresh start.
	resumed bool
	// owedPrompt is the launch prompt until the runner submits it or atrium types it again. See retypeLaunchPrompt.
	owedPrompt atomic.Pointer[string]
	// openingPrompt is a launch prompt atrium types once the runner is ready, for a row with no prompt_args. See hookless.go.
	openingPrompt atomic.Pointer[string]
	// openingTyped is when the opening prompt was last typed and openingTries how often, until output shows it taken.
	openingTyped atomic.Int64
	openingTries atomic.Int32
	// sessionTry is when an opencode card last asked for its session id. See claimOpencodeSession.
	sessionTry atomic.Int64
	// esc follows the output stream's escape state and markPending is a clear mark waiting for ground state, with
	// markHeld the bytes that have gone by since. All under mu. See `markClear`.
	esc         screen.EscParser
	fed         int64 // runner bytes written through writeLocked, so a mark can be placed in the host's offsets
	markPending bool
	markHeld    int
	markTimer   *time.Timer
	// afterFunc schedules the mark hold timer. Nil means time.AfterFunc, a test sets it to fire by hand.
	afterFunc func(time.Duration, func()) *time.Timer
	// dir is the directory the process was started in, for every launch. It is
	// the one directory the process holds, so it is what the worktree-gone
	// reaper asks about. Never the session's live cwd.
	dir string
	// spec is what to run to try again, without the resume. Empty when there
	// is nothing to fall back to.
	spec *launchSpec

	mu  sync.Mutex
	buf *ringBuffer
	// carried is what the card's terminal held before the last restart, and
	// the width it was composed at. See `carryover.go`: a restart destroys
	// every ring, so without this a resumed fixture attaches to a terminal
	// that starts at "just now".
	//
	// Kept beside the ring rather than loaded into it. The ring is a stream
	// with one set of width marks and these bytes came from another process,
	// so writing them in would file the new runner's first output under the
	// old runner's width.
	carried *carryover
	// views is what size each attached viewer can draw. See `setViewport`:
	// the pty gets the widest width and the shortest height of them, because
	// a shared terminal has one size and several windows.
	views map[any]viewport
	// viewSeq is when each viewer last had focus or input, from `activeSeq`. See `touchViewport`.
	viewSeq   map[any]uint64
	activeSeq uint64
	// resizeMu is held across the whole of a viewport change: record the
	// viewer, compute the agreed size, the guard, the mark and the pty resize.
	// Without it two viewers computing A then B could apply B then A, leaving
	// the pty and the ring's marks at a stale size. Lock order is resizeMu then
	// mu, never the other way. Nothing else takes it, and a Resize on a pty is
	// a quick call, so it is never held across anything that waits on a peer.
	resizeMu sync.Mutex
	// pendingRows is an agreed height waiting out the hold, 0 for none, and
	// pendingGen counts every change to it so a superseded timer knows. All
	// three are guarded by resizeMu. See `holdHeight`.
	pendingRows  int
	pendingGen   uint64
	pendingTimer *time.Timer
	// hold is how long a new height must hold before the pty takes it. Zero
	// means `heightHold`. A field so a test can shorten one runner's hold
	// without touching any other runner's.
	hold time.Duration
	// onSized is told the size the pty takes each time a viewer's size moves
	// it, so the daemon can remember what the room is watched at. Nil for a
	// shell and in tests that do not care. See `noteRoomSize`.
	onSized func(cols, rows int)
	// resized is closed and replaced every time the pty changes size, so
	// every attach can tell its viewer at once. See `sizeChanged`.
	resized   chan struct{}
	watchers  map[chan []byte]struct{}
	done      chan struct{}
	exitOnce  sync.Once
	closeOnce sync.Once
	// seen is when somebody was last attached, which only a shell reads.
	//
	// A runner is kept alive by being a runner: it holds the work, and closing
	// it because nobody was looking would throw away what it was doing. A
	// shell has no work, so the question "is anyone still interested in this"
	// is the only thing that decides whether it should still be running.
	seen time.Time
	// IS THE OPERATOR PART WAY THROUGH SOMETHING. Two facts, kept here rather
	// than in the browser.
	//
	// UNDER `typeMu`, NOT `r.mu`, and that split is the whole input-lag fix. The
	// operator's keystroke path (`noteOperatorTyped`) touches only these two
	// fields, so it must never wait behind anything that holds `r.mu` or behind a
	// peer injection typing a message into the terminal. Giving the typing state
	// its own small lock means a human keystroke is recorded immediately whatever
	// else is going on, which is what the operator sitting at the keyboard feels.
	// See `noteOperatorTyped`, `howBusy` and `injectPeer`.
	//
	// `line` is atrium's model of what is on the operator's current line, the
	// text and not a count, and `lastTyped` is when the most recent keystroke
	// landed. Between them they answer the only question that decides whether
	// another session may type into this terminal. A line typed and then
	// backspaced all the way back reads as EMPTY. Terminal reports (focus,
	// mouse, device and cursor replies) move neither. See typedline.go,
	// `noteOperatorTyped` and `peerGateOpen`.
	//
	// THE DAEMON IS THE RIGHT PLACE and the board is not, even though the
	// board already tracks something similar for path completion. That copy is
	// per viewer, dies on reload, and would make a decision about the pty
	// depend on which tab happens to be open. This one sees every byte,
	// because atrium is the only way the operator can type into a supervised
	// session: every keystroke arrives over the attach websocket and goes
	// through `Write`. There is no second writer to miss.
	//
	// The INPUT side only. What the runner did with those bytes is not knowable
	// from here and does not matter: the question is whether the operator is
	// mid-thought, and only their own keystrokes answer it. Reading the
	// runner's output to guess at this is the line `B2-20` declines to cross,
	// and it would be a guess where this is a record.
	typeMu    sync.Mutex
	line      typedLine
	lastTyped time.Time
	// lastEnter is lastTyped when the keystroke was an Enter that ended its frame, the
	// submit. A prompt hook that follows it is that submit. See `resetLine`.
	lastEnter time.Time
	// keySeq counts keystroke frames, enterSeq is keySeq at the last submit, and
	// peerKeySeq is keySeq when atrium last submitted a peer's message. Counters,
	// not times: two keys in one clock tick (Windows) tie on a timestamp.
	keySeq, enterSeq, peerKeySeq uint64
	// promptSeq is keySeq when the last prompt hook arrived. See `resetLineAtStop`.
	promptSeq uint64
	// peerSent is when atrium last submitted ANOTHER SESSION'S message here, or
	// a labelled after-restart wake. The prompt that follows is not the operator, and
	// must not mark the turn seen or its questions answered. See
	// `promptWasPeer` and docs/runtime/seen-design.md.
	peerSent time.Time
	// peerCause is what that submission was, a say or a wake, for the usage
	// record. See usage.go.
	peerCause string
	// peerBanner is the banner that submission carried.
	peerBanner string
	// onKey is called after every operator keystroke is recorded, outside
	// typeMu. It is how a deferred peer message learns the operator is back at
	// the keyboard and re-arms its retry to the front of the backoff. Nil when
	// nothing is waiting, which is the overwhelming common case, so the keystroke
	// path pays one atomic load and no more. See `pendingInjector`.
	onKey atomic.Pointer[func()]
	// pasteMu is the input lock. injectPeer holds it across the whole paste and
	// Enter, and the operator's keystroke WRITES take it too, so a peer's paste
	// and the human's typing can never interleave their bytes on the pty. It is
	// only ever contended when a peer message is being typed into a terminal the
	// gate already judged idle, so in practice the human is not typing and the
	// lock is invisible. It guards the pty WRITE only, never the typing-state
	// bookkeeping, which stays on typeMu and is never blocked. See
	// `writeOperatorInput` and `injectPeer`.
	pasteMu sync.Mutex
	// lagRead is when the pty last handed over output, in unix nanoseconds, so
	// an attach's echo line can split the runner's time from atrium's. Only
	// written while input-lag logging is on. See inputlag.go.
	lagRead atomic.Int64
	// lastOut is when the pty last handed over output, in unix nanoseconds. Read
	// by the looks-idle watch (looksidle.go) and nothing else. One atomic store
	// per chunk, outside r.mu.
	lastOut atomic.Int64
	// wake is called on the next output or operator keystroke, and is nil unless
	// the card is flagged as looking idle, so both paths pay one atomic load.
	// See looksidle.go.
	wake atomic.Pointer[func(cause string)]
	// injectMu serializes peer injections against each other, so two peers do
	// not interleave their banners and bodies into the pty. It is DELIBERATELY
	// NOT `r.mu`: `injectPeer` holds it across the sayThenEnter pause, and if
	// that were `r.mu` the pause would stall output `fanout` and, before the
	// typing state moved to `typeMu`, every operator keystroke. This lock is
	// contended only by other injections, which are rare and already serial in
	// spirit. See `injectPeer`.
	injectMu sync.Mutex
	// echoPeers turns on shared multi-pane input: keystrokes from one attach
	// are mirrored display-only to the other attaches of this runner. OFF by
	// default, because an unconditional echo doubles every character in a cooked
	// shell. See `setEchoPeers` and `echoToPeers`.
	//
	// AN ATOMIC so the common OFF case costs a single load and never takes
	// `r.mu`. `echoToPeers` is on the operator's keystroke path (one call per
	// keystroke), and a plain bool under `r.mu` there would put every keystroke
	// behind whatever else holds `r.mu`, which is the lag this fix removes.
	echoPeers atomic.Bool
	// plainBanner is a runner whose input parser reads a typed colour code as a mouse report, so its banner is typed bare.
	plainBanner bool
	// reattached is set when a daemon picked this runner up from the pty host instead of starting it. Its activity
	// counts (subagents, background work) began at zero in this process, which reads as idle, so it is not idle
	// parkable until its runner posts a fresh Stop, and reattachedAt is when this daemon took it over. See adoptLive.
	reattached   atomic.Bool
	reattachedAt time.Time
}

// closePTY closes the pseudo terminal, at most once.
//
// TWO PATHS REACH IT. `windDown` closes the terminal when a runner will not
// take the hint, and `awaitExit` closes it when `cmd.Wait` returns, which is
// what closing it caused.
//
// A double close of a Windows handle is not a Go panic. The process disappears
// with no output at all: no stack, no exit message, nothing in a log. That is
// why the guard is here rather than a check at either call site.
func (r *runner) closePTY() {
	r.closeOnce.Do(func() {
		if t := r.tm(); t != nil {
			_ = t.Close()
		}
	})
}

// touch marks this terminal as looked at just now.
func (r *runner) touch() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seen = time.Now()
}

func (r *runner) lastSeen() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.seen
}

// watching says whether anybody is attached right now.
func (r *runner) watching() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.watchers) > 0
}

// typedWithin says whether a keystroke landed in the last d.
func (r *runner) typedWithin(d time.Duration) bool {
	r.typeMu.Lock()
	defer r.typeMu.Unlock()
	return !r.lastTyped.IsZero() && time.Since(r.lastTyped) < d
}

// Say types text into the runner and then presses Enter, as two separate
// writes.
//
// NOT ONE WRITE, and the difference is the whole function.
//
// A TUI decides whether input is TYPED or PASTED from how it arrives, and a
// burst is a paste. `text + "\r"` in a single write is one burst, so the
// trailing carriage return is read as part of the pasted text rather than as
// the key that submits it. The message lands in the prompt, a newline appears,
// and nothing is sent: the operator ends up switching to the terminal and
// pressing Enter themselves, which is the whole thing they were avoiding.
//
// The pause is what separates them. It is short enough not to be felt and long
// enough to end the burst.
//
// Every path that says something to a session goes through here: a message, a
// note being sent, and an action's prompt.
func (r *runner) Say(text string) error {
	if err := r.Write([]byte(text)); err != nil {
		return err
	}
	time.Sleep(sayThenEnter)
	return r.Write([]byte("\r"))
}

// SayPasted adds bracketed paste markers when the runner supports them.
// This keeps long peer messages together even if the PTY delivers chunks
// (B2-47). Other runners get plain text to avoid displaying escape sequences.
func (r *runner) SayPasted(text string) error {
	if err := r.Write([]byte(screen.BracketedPaste(text))); err != nil {
		return err
	}
	time.Sleep(sayThenEnter)
	return r.Write([]byte("\r"))
}

// How long between the text and the Enter that sends it.
const sayThenEnter = 140 * time.Millisecond

// Write sends keystrokes to the runner. Nothing arbitrates between two
// attachers typing at once, which is the same situation as two hands on one
// keyboard.
//
// THE LOOP IS THE POINT. An io.Writer is allowed to take fewer bytes than it
// was given and return no error, and this is the one funnel every keystroke,
// paste, message, note and action prompt passes through. Ignoring the count
// means atrium reports success with the tail of the input gone, and nothing
// downstream can tell, because the only party that knew was the line that
// threw the number away. `Say` makes that silence dangerous: it writes the
// text and then writes the Enter, so a short first write gets a HALF PROMPT
// SUBMITTED to an agent.
//
// NO SLEEP BETWEEN THE PARTS, and that is the constraint the obvious
// implementation breaks. The burst is load bearing. A TUI decides input is a
// paste rather than typing from how fast it arrives, `Say` depends on that,
// and the board sends a paste as one frame for the same reason. A pause here
// would split one paste into two and undo both. Continue immediately.
func (r *runner) Write(p []byte) error {
	for len(p) > 0 {
		n, err := r.tm().Write(p)
		if err != nil {
			return err
		}
		if n <= 0 {
			// No progress and no error. Looping again would spin forever, so
			// call it what it is rather than hang the caller.
			return io.ErrShortWrite
		}
		p = p[n:]
	}
	return nil
}

// The bracketed paste markers the board wraps a paste in.
var (
	pasteStart = []byte("\x1b[200~")
	pasteEnd   = []byte("\x1b[201~")
)

// noteOperatorTyped records that the PERSON sent these bytes.
//
// Called from the attach socket and from nowhere else, which is what makes it
// trustworthy: `Say` and the peer bus also reach `Write`, and counting their
// bytes here would have atrium deciding the operator was busy because atrium
// had just typed something.
//
// NOT EVERY BYTE ON THE SOCKET IS A KEY. The terminal answers focus changes,
// clicks and queries on the same channel, and a frame of nothing but those
// leaves the line, the idle clock and any waiting message exactly as they were.
// Counting them is how clicking into a terminal held every say to it.
//
// What each key does to the line is `typedLine.feed`'s. Enter, control-c and
// control-u empty it. Backspace takes a character, and control-backspace,
// alt-backspace and control-w take a word. Shift-enter (ESC CR), ctrl-enter (a
// bare newline) and a carriage return inside a bracketed paste are newlines IN
// the prompt, not a send: reading them as a submit once opened the gate on a
// half-written message.
func (r *runner) noteOperatorTyped(p []byte) bool {
	if len(p) == 0 {
		return false
	}
	// typeMu, not r.mu: a human keystroke's bookkeeping must never wait behind a
	// peer injection or output fanout. See the runner struct's typeMu note.
	r.typeMu.Lock()
	keyed := r.line.feed(p)
	if keyed {
		r.lastTyped = time.Now()
		r.keySeq++
		if p[len(p)-1] == '\r' {
			r.lastEnter = r.lastTyped
			r.enterSeq = r.keySeq
		}
	}
	r.typeMu.Unlock()
	if !keyed {
		return false
	}
	// Outside typeMu, and last, so the reset a deferred message does cannot
	// deadlock against the lock this just held. A keystroke means the operator
	// is at the keyboard now, so any peer message waiting on a long backoff
	// interval is re-armed to retry soon. Nil unless something is waiting, which
	// is one atomic load on the common path. See `pendingInjector`.
	if h := r.onKey.Load(); h != nil {
		(*h)()
	}
	if w := r.wake.Load(); w != nil {
		(*w)("keystroke")
	}
	return true
}

// takeSubmitted is the line the operator last sent with Enter, once. Empty when
// there is none, or when atrium could not follow the line exactly.
func (r *runner) takeSubmitted() string {
	r.typeMu.Lock()
	defer r.typeMu.Unlock()
	s := r.line.submitted
	r.line.submitted = ""
	return s
}

// peerQuiet is how long after the operator's last keystroke a terminal is
// still considered theirs.
//
// Short, because the common case this exists for is an agent talking to an
// agent while nobody is at the keyboard, and a long window would make that the
// uncommon case. Long enough that a pause for thought between two commands is
// not read as having walked away.
const peerQuiet = 20 * time.Second

// peerGateIdle is how long the operator must have been off the keyboard before
// a peer message may be typed in, on top of the line being empty.
//
// Short, because the case this feature exists for is an agent talking to an
// agent while nobody is there, and a long wait would make that the slow path.
// Long enough that the gap between two keystrokes of ordinary typing never
// opens the gate mid-line, so a message can only land in a genuine pause.
const peerGateIdle = 2 * time.Second

// howBusy says whether another session may type into this terminal now.
//
// Three answers, and they are the design rather than an implementation
// detail. See `handleTell`.
type peerRoom int

const (
	// peerFree is nobody attached, or attached and long since idle. Type it
	// and press Enter: an agent talking to an agent while the operator is
	// asleep is the whole case this feature exists for, and a message that
	// does not submit does nothing.
	peerFree peerRoom = iota
	// peerWatching is somebody attached who typed recently, with no part
	// written line. Type it, attributed, and DO NOT press Enter. The operator
	// considers the pty shared, so the text goes in, and submitting under
	// somebody's hands is a different act from putting text in front of them.
	peerWatching
	// peerMidLine is a part written line. Never type. This is the case the old
	// refusal protected and it stays protected.
	peerMidLine
)

// Reads the typing state under typeMu, the same small lock noteOperatorTyped
// writes it under, so this can be asked at any moment without contending with a
// peer injection or output fanout.
func (r *runner) howBusy() peerRoom {
	r.typeMu.Lock()
	defer r.typeMu.Unlock()
	r.line.settle()
	if !r.line.empty() {
		return peerMidLine
	}
	if !r.lastTyped.IsZero() && time.Since(r.lastTyped) < peerQuiet {
		return peerWatching
	}
	return peerFree
}

// peerGateOpen reports whether a peer message may be typed into this terminal
// right now.
//
// THE GATE, and it is stricter than `howBusy`. Two things have to hold at once:
// the operator's current line is empty (`typedLine.empty`, which counts a line
// typed and then backspaced to nothing as empty), and no keystroke has landed
// in the last `peerGateIdle`. So a message lands only in a real gap, never into
// a part written line and never a fraction of a second after the operator
// stopped. A terminal nobody has ever typed into is open at once, which is the
// agent-to-agent case this exists for.
//
// Read under typeMu, the same small lock the keystroke path writes, so it can
// be asked at any moment without waiting behind a peer injection or fanout.
func (r *runner) peerGateOpen() bool {
	r.typeMu.Lock()
	defer r.typeMu.Unlock()
	open, _ := r.gateLocked()
	return open
}

// gateLocked is the gate and the reason for it, in words the readout shows.
// The caller holds typeMu.
func (r *runner) gateLocked() (bool, string) {
	r.line.settle()
	if why := r.wedgedLocked(); why != "" {
		return false, why
	}
	if r.line.unsure != "" {
		return false, "not sure what is on the line, after " + r.line.unsure
	}
	if n := r.line.count(); n > 0 {
		return false, fmt.Sprintf("%d unsent character(s) on the line", n)
	}
	if r.lastTyped.IsZero() {
		return true, "nothing typed here yet"
	}
	if since := time.Since(r.lastTyped); since < peerGateIdle {
		return false, fmt.Sprintf("line empty, waiting for %s of quiet", peerGateIdle)
	}
	return true, "line empty and quiet"
}

// wedgedLocked says so when the line has sat inside a paste, non empty and with
// no key, for over `pasteWedged`: an end marker that never came, or a submit read
// as text. Empty otherwise. Logged once per occurrence, so the next one is
// findable. The caller holds typeMu.
func (r *runner) wedgedLocked() string {
	if !r.line.inPaste || r.line.count() == 0 || r.lastTyped.IsZero() {
		return ""
	}
	quiet := time.Since(r.lastTyped)
	if quiet < pasteWedged {
		return ""
	}
	why := fmt.Sprintf("a paste has been open with no key for %ds, %d character(s) on the line, "+
		"so its end marker was probably lost", int(quiet.Seconds()), r.line.count())
	if !r.line.wedgeLogged {
		r.line.wedgeLogged = true
		log.Printf("[atrium] %s: typing model stuck in a paste: %s", r.taskID, why)
	}
	return why
}

// resetLine empties the typing model after a prompt hook, when that prompt
// certainly emptied the runner's prompt. It does not when a key landed after the
// prompt began, because then there is a draft the model rightly holds.
//
// The prompt began at the operator's Enter (the last key, so `lastEnter`) or at
// atrium's own submit of a peer's message (`peerSent`). A Stop is NOT a reset:
// an operator can have a draft up when a turn ends, which `resetLineAtStop`
// tells apart. Reports whether it cleared.
func (r *runner) resetLine() bool {
	r.typeMu.Lock()
	defer r.typeMu.Unlock()
	// Where the keys stood when the turn began, so a Stop can tell a draft typed
	// since from a line the prompt already took.
	r.promptSeq = r.keySeq
	if r.line.empty() && len(r.line.text) == 0 && len(r.line.pending) == 0 && !r.line.inPaste {
		return false
	}
	if r.keySeq > r.enterSeq && r.keySeq > r.peerKeySeq {
		return false
	}
	r.line.clear()
	return true
}

// resetLineAtStop empties the typing model when a turn ends, if no key has
// landed since its prompt began. A turn ran, so whatever the model held when it
// began was sent, even by a path atrium never saw as Enter (the board's compose
// bar, a paste the runner submitted itself), which `resetLine` refuses because a
// key came after the last Enter it knew of. A key after the prompt is a draft
// the human is writing now, and stays. Reports whether it cleared.
func (r *runner) resetLineAtStop() bool {
	r.typeMu.Lock()
	defer r.typeMu.Unlock()
	if r.line.empty() && len(r.line.text) == 0 && len(r.line.pending) == 0 && !r.line.inPaste {
		return false
	}
	if r.keySeq > r.promptSeq {
		return false
	}
	r.line.clear()
	return true
}

// typingState is what the board's typing readout shows: atrium's model of the
// operator's line and the gate it drives. See `handleTypingState`.
type typingState struct {
	Line    string `json:"line"`
	Count   int    `json:"count"`
	Unsure  string `json:"unsure,omitempty"`
	InPaste bool   `json:"in_paste"`
	// SinceMS is how long ago the last keystroke landed, or -1 for never.
	SinceMS int64  `json:"since_ms"`
	Open    bool   `json:"open"`
	Reason  string `json:"reason"`
	// Exact is true only when `Line` is certainly, character for character, what is on the prompt: something is
	// there, no key took the model out of what it can follow, nothing was pushed off the front, and no paste is open.
	// "Let it through" retypes the line only when this is true. See letthrough.go.
	Exact bool `json:"exact"`
	// Shown is the text to show a person as what is on the line, and ShownFrom says where it came from. See `lineShown`.
	Shown     string `json:"shown,omitempty"`
	ShownFrom string `json:"shown_from,omitempty"`
}

// typing reads the state under typeMu. Only the readout asks, and only while
// it is switched on, so the keystroke path pays nothing for it.
func (r *runner) typing() typingState {
	r.typeMu.Lock()
	defer r.typeMu.Unlock()
	s := typingState{
		Line:    string(r.line.text),
		Count:   r.line.count(),
		Unsure:  r.line.unsure,
		InPaste: r.line.inPaste,
		SinceMS: -1,
	}
	if !r.lastTyped.IsZero() {
		s.SinceMS = time.Since(r.lastTyped).Milliseconds()
	}
	s.Open, s.Reason = r.gateLocked()
	s.Exact = r.line.exactLocked()
	return s
}

// writeOperatorInput writes the operator's own keystrokes to the pty under the
// input lock, so a peer's paste in flight and the human's typing never
// interleave their bytes.
//
// The lock, not the bookkeeping. `noteOperatorTyped` has already recorded the
// keystroke under typeMu and returned, so the typing state is never delayed.
// Only the bytes wait here, and only for the paste window of a message the gate
// already judged the terminal idle enough to take, which is a window the
// operator is by definition not typing in. See `injectPeer`.
func (r *runner) writeOperatorInput(p []byte) error {
	r.pasteMu.Lock()
	defer r.pasteMu.Unlock()
	return r.Write(p)
}

// injectPeer types a peer's message into the terminal and presses Enter, once,
// if the gate is open right now. It reports whether it did.
//
// TRY ONCE, ATOMICALLY. The waiting and the retrying are the caller's, in
// `pendingInjector`. This is the single indivisible act of putting a message
// on screen and submitting it, and the operator can neither tangle their typing
// into it nor be made to wait behind it.
//
// The gate is stricter than the old midLine refusal: `peerGateOpen` requires an
// empty line AND `peerGateIdle` of quiet. When it is open there is exactly one
// outcome, the message is typed and submitted. There is no "leave it unsent in
// the prompt" any more, because unsent peer text sitting in the operator's
// prompt is the thing the operator wanted gone. If the gate is not open the message is
// not touched, and the caller defers it.
//
// THE INPUT LOCK closes the tangle race without ever blocking the keystroke
// bookkeeping. `pasteMu` is held across the banner, body, pause and Enter, so
// an operator keystroke's BYTES wait behind the paste rather than landing in
// the middle of it. Their recording under typeMu is not blocked, so the typing
// state stays instant, which is the input-lag fix this branch is built on.
//
//   - A keystroke that lands the instant before the lock fails the re-check
//     under `pasteMu` and the paste is ABORTED with nothing written, so the
//     operator wins and the caller re-waits.
//   - A keystroke that lands during the paused window waits on `pasteMu`. The
//     message submits cleanly on its own line and the operator's byte starts a
//     fresh line after the lock releases, so nothing is ever tangled.
//
// The banner carries no carriage return (see peerBanner), so nothing can submit
// before the deliberate Enter below.
func (r *runner) injectPeer(banner, body string) (bool, error) {
	return r.injectPeerIf(banner, body, nil)
}

// injectPeerIf is injectPeer with a further condition, checked under the same
// locks and right after the gate, so the condition and the write are one step.
// The new-context cycle asks its quiet check here. A nil `ok` asks nothing more.
// `ok` must not take injectMu or pasteMu.
func (r *runner) injectPeerIf(banner, body string, ok func() bool) (bool, error) {
	return r.inject(banner, body, ok, false)
}

// injectForced is injectPeer with the typing gate skipped: the operator or a peer said `force`, because the gate could
// not tell it the line was clear (after a room restart it cannot) and holding the message was the worse answer. It
// takes the same locks, so an operator key in flight is still never tangled into the paste. The caller has already
// refused a dialog and a new-context cycle, which are not the gate's to override.
func (r *runner) injectForced(banner, body string, ok func() bool) (bool, error) {
	return r.inject(banner, body, ok, true)
}

// forceRefusal is why a PEER's force may not type now, or "" when it may. A peer is not the human at the keyboard, so
// force lets it past one thing only: a line the gate cannot read (after a reattach). A part written line atrium KNOWS
// of, a paste gone wrong, and a keystroke inside peerGateIdle all still hold, because the Enter would submit the
// operator's half typed words with the message glued on. The caller holds typeMu.
func (r *runner) forceRefusalLocked() string {
	open, why := r.gateLocked()
	if open {
		return ""
	}
	if r.line.unsure == "" || r.wedgedLocked() != "" {
		return why
	}
	if !r.lastTyped.IsZero() && time.Since(r.lastTyped) < peerGateIdle {
		return fmt.Sprintf("a key was pressed in the last %s", peerGateIdle)
	}
	return ""
}

func (r *runner) forceRefusal() string {
	r.typeMu.Lock()
	defer r.typeMu.Unlock()
	return r.forceRefusalLocked()
}

// peerForceOK is forceRefusal as the `ok` check of injectForced, so it is judged under the input lock at the moment of
// writing.
func (r *runner) peerForceOK() bool { return r.forceRefusal() == "" }

func (r *runner) inject(banner, body string, ok func() bool, force bool) (bool, error) {
	r.injectMu.Lock()
	defer r.injectMu.Unlock()
	// The input lock, held across the whole paste. Taken before the gate is
	// re-checked so a keystroke that raced us to the lock is already recorded
	// and closes the gate below.
	r.pasteMu.Lock()
	defer r.pasteMu.Unlock()
	if !force && !r.peerGateOpen() {
		return false, nil
	}
	if ok != nil && !ok() {
		return false, nil
	}
	if r.plainBanner {
		banner = string(screen.StripSGR([]byte(banner)))
	}
	// BEFORE THE BYTES, so the mark is in the stream ahead of anything the clear
	// makes the runner draw. A new-context cycle types `/clear` here.
	if isClearCommand(body) {
		r.markClear()
	}
	// r.Write goes straight to the pty and takes no runner lock. The operator's
	// own writes are held on pasteMu, which this owns, for the duration.
	if err := r.Write([]byte(banner + body)); err != nil {
		return false, err
	}
	// The pause is what separates the text from the Enter, so a TUI reads the
	// Enter as the key that submits rather than as part of a paste. See Say.
	time.Sleep(sayThenEnter)
	if err := r.Write([]byte("\r")); err != nil {
		return false, err
	}
	// A banner is a peer's or atrium's own, like the after-restart wake. The
	// operator's own channel types with none.
	r.typeMu.Lock()
	if banner != "" {
		r.peerSent = time.Now()
		r.peerKeySeq = r.keySeq
		r.peerCause = causeOfBanner(banner)
		r.peerBanner = banner
	}
	seq := r.keySeq
	r.typeMu.Unlock()
	go r.resubmitIfStuck(seq)
	return true, nil
}

// defaultStuckAfter is how long a typed say gets to submit before the screen is read for it still sitting on the line.
const defaultStuckAfter = 700 * time.Millisecond

// resubmitIfStuck presses Enter again when a say's own Enter was eaten: a long paste is still being taken in when the
// first one lands, so the text sat on the prompt and the operator's next typing joined it. Only while no human key has
// landed since the say, and at most twice.
func (r *runner) resubmitIfStuck(seq uint64) {
	for range 2 {
		wait := r.stuckAfter
		if wait == 0 {
			wait = defaultStuckAfter
		}
		time.Sleep(wait)
		r.pasteMu.Lock()
		r.typeMu.Lock()
		quiet := r.keySeq == seq
		r.typeMu.Unlock()
		if !quiet || !r.inputLineHoldsText() {
			r.pasteMu.Unlock()
			return
		}
		_ = r.Write([]byte("\r"))
		r.pasteMu.Unlock()
	}
}

// peerPromptCause is promptWasPeer with what the prompt was, or "" for the
// operator's.
func (r *runner) peerPromptCause(at time.Time) string {
	if !r.promptWasPeer(at) {
		return ""
	}
	r.typeMu.Lock()
	defer r.typeMu.Unlock()
	return r.peerCause
}

// promptWasOwn reports whether a prompt arriving now is a turn atrium started for itself: the new-context cycle,
// a restart wake or wrap, or an unexpected-exit notice.
func (r *runner) promptWasOwn(at time.Time) bool {
	if !r.promptWasPeer(at) {
		return false
	}
	r.typeMu.Lock()
	defer r.typeMu.Unlock()
	switch r.peerBanner {
	case cycle.NewContextLabel, cycle.WakeLabel, cycle.WrapLabel, exitLabel:
		return true
	}
	return false
}

// promptWasPeer reports whether a prompt arriving now is the peer message
// atrium just submitted, rather than the operator: one was submitted inside
// `peerPromptWindow` and the operator has not typed since.
func (r *runner) promptWasPeer(at time.Time) bool {
	r.typeMu.Lock()
	defer r.typeMu.Unlock()
	if r.peerSent.IsZero() || at.Sub(r.peerSent) > peerPromptWindow {
		return false
	}
	// Strictly before: the gate only lets a peer type after two seconds of quiet,
	// so a keystroke stamped the same instant came after it.
	return r.lastTyped.Before(r.peerSent)
}

// A pseudo terminal has ONE size and a shared session has several viewers.
//
// This used to be a pass-through, so the last browser to resize won and every
// other viewer kept drawing at its own width. The result is not a cosmetic
// mismatch: the runner wraps its output for the size it was told, the wider
// viewer renders those already-wrapped lines against a wider grid, and the
// screen fills with torn text, duplicated status lines and rows that never
// clear. Dragging a shared window resized somebody else's terminal.
//
// THE WIDEST VIEWER SETS THE WIDTH, and the shortest sets the height.
//
// The width used to follow the smallest viewer, which is what every multiplexer
// settled on, and it is the wrong answer for Claude Code. Claude redraws its
// whole conversation on every width change and never clears the scrollback
// first, so a phone or a narrow popped-out window attaching dragged every other
// window's session down to its width and left a complete copy of the transcript,
// composed at that width, in everybody's scrollback for good. One narrow viewer
// cost everyone.
//
// So a viewer narrower than the pty keeps the pty's width and draws it in a box
// that scrolls sideways. The daemon tells each viewer the pty's size with a
// `{"t":"size"}` frame (see `attach.go`), and the board sizes xterm to it (see
// `applyPtyWidth`). The narrow reader pays with a horizontal scrollbar, and
// nobody else pays at all.
//
// WIDEST RATHER THAN THE ONE THAT LAST TYPED. Last-typed moves the width every
// time a different person types, and each move is a full reprint, which is the
// churn this block exists to stop. Widest moves only when a wider window
// arrives or the widest one leaves, it never needs to know who is typing, and
// the answer does not depend on the order the frames arrive in.
//
// ROWS STILL FOLLOW THE SHORTEST. A pty taller than a pane puts the runner's
// prompt below the pane's bottom edge, and a height change does not reflow the
// history the way a width change does.
//
// THE PTY MOVES ONLY WHEN THE AGREED SIZE ACTUALLY CHANGES, which is the whole
// of the resize-sanity fix. The pty used to be resized on every attach, detach
// and drag, so a `Resize` to the size it already was still raised SIGWINCH and
// every viewer repainted. One console's drag flickered the others even when it
// changed nothing binding.
//
// So `setViewport` and `dropViewport` compute the agreed size and resize only
// when it differs from the size the pty is already at. A viewer narrower than
// the current width drags freely and touches nobody. An attach or detach that
// does not change the agreed size lays no mark and repaints no one. See
// `docs/terminal/terminal-resize-decoupling-design.md`.
//
// A NEW HEIGHT HAS TO HOLD FOR HALF A SECOND FIRST. The inbox ConPTY answers a
// row change with a bare `ESC [ H` repaint that files the top rows into its own
// history, which is never sent, and two changes close together (50, 40, 50)
// are often painted once, as a same-height repaint shifted up. Downstream that
// overwrites rows in place and they never reach anybody's scrollback: ten
// lines of a reply were lost that way. The shortest viewer reattaching while
// another is attached is exactly that flip, because its old socket is dropped
// before its new one says how big it is. So the width is applied at once, and
// a height only once it has held for `heightHold`. See `holdHeight`, and
// `docs/backlog-2.md` item 74.
type viewport struct{ cols, rows int }

// heightHold is how long a new agreed height must hold before the pty takes
// it. Twice the board's own 250 ms settle, and far longer than a reattach.
const heightHold = 500 * time.Millisecond

// setViewport records one viewer's size and applies the agreed one, but only
// when it changed.
//
// Keyed by the attachment rather than counted, because a viewer that goes away
// has to stop constraining the others: a phone that attached once and closed
// its tab would otherwise hold the session at eighty columns forever.
func (r *runner) setViewport(id any, cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	r.resizeMu.Lock()
	defer r.resizeMu.Unlock()
	r.mu.Lock()
	if r.views == nil {
		r.views = map[any]viewport{}
	}
	// THE FIRST VIEWER APPLIES BOTH SIZES AT ONCE. The hold below stops a flip
	// BETWEEN viewers, and with nobody attached before this one there is nothing
	// to flip from. Holding the height anyway made a fresh attach two resizes,
	// each ending in a repaint that filed the same lines twice. Any viewer after
	// the first, and every later change, still goes through the hold.
	first := len(r.views) == 0
	r.views[id] = viewport{cols, rows}
	agreed := r.agreedLocked()
	r.mu.Unlock()
	err := r.applyViewport(agreed, first)
	if r.onSized != nil {
		r.onSized(r.buf.CurrentSize())
	}
	return err
}

// applyViewport moves the pty toward the agreed size: the width at once, the
// height through the hold. Called under resizeMu.
//
// `together` skips the hold and moves both in one resize, for the first viewer.
func (r *runner) applyViewport(agreed viewport, together bool) error {
	// THE GUARD. A resize to the size the pty is already at is not free: it
	// raises SIGWINCH and repaints every viewer, which is exactly the churn one
	// console's drag inflicted on the others. Skip it when nothing moved.
	curCols, curRows := r.buf.CurrentSize()
	var err error
	if together {
		// A height still waiting from a viewer that has since left is stale.
		stale := r.pendingRows != 0
		r.cancelHeld()
		if agreed.cols != curCols || agreed.rows != curRows {
			r.buf.SetSize(agreed.cols, agreed.rows)
			err = r.tm().Resize(agreed.cols, agreed.rows)
			r.noteResized()
		} else if stale {
			r.noteResized()
		}
		return err
	}
	if agreed.cols != curCols {
		// Marked BEFORE the resize, so the first byte drawn at the new width is
		// already on the new side of the mark. The other order leaves a repaint
		// filed under the width it replaced, which is the whole bug.
		//
		// At the rows ALREADY APPLIED, never the agreed ones, or a width change
		// would carry a new height straight past the hold.
		r.buf.SetSize(agreed.cols, curRows)
		err = r.tm().Resize(agreed.cols, curRows)
		r.noteResized()
	}
	r.holdHeight(agreed.rows, curRows)
	return err
}

// holdHeight starts, keeps, restarts or cancels the wait before a new height
// is applied. Called under resizeMu.
//
// While a height waits, `CurrentSize` still reports the APPLIED one, so the
// viewers, the ring's marks and the replay all agree with the pty.
func (r *runner) holdHeight(want, applied int) {
	switch {
	case want == applied:
		// The flip came back before the hold ran out: nothing to apply.
		if r.pendingRows != 0 {
			r.cancelHeld()
			r.noteResized()
		}
	case want == r.pendingRows:
		// Still the value already waiting, so it keeps counting from when it
		// was first seen.
	default:
		superseded := r.pendingRows != 0
		r.cancelHeld()
		r.pendingRows = want
		gen := r.pendingGen
		hold := r.hold
		if hold <= 0 {
			hold = heightHold
		}
		r.pendingTimer = time.AfterFunc(hold, func() { r.applyHeld(gen) })
		if superseded {
			r.noteResized()
		}
	}
}

// cancelHeld forgets a waiting height. The generation moves too, so a timer
// that already fired and is waiting on resizeMu finds itself stale.
func (r *runner) cancelHeld() {
	if r.pendingTimer != nil {
		r.pendingTimer.Stop()
		r.pendingTimer = nil
	}
	r.pendingRows = 0
	r.pendingGen++
}

// applyHeld is the hold running out. The viewers are read again rather than
// trusted, because the timer was set by a state that may have gone.
//
// A cancel here RE-TELLS, with no resize, so no viewer can stay out of step
// with the size the pty is really at. Each attach sends a frame only when the
// size differs from what it last told, so a re-tell costs nothing on the wire.
func (r *runner) applyHeld(gen uint64) {
	r.resizeMu.Lock()
	defer r.resizeMu.Unlock()
	if gen != r.pendingGen {
		return
	}
	pending := r.pendingRows
	r.cancelHeld()
	// Never a dead terminal, for the reason `dropViewport` gives.
	select {
	case <-r.done:
		return
	default:
	}
	r.mu.Lock()
	agreed := r.agreedLocked()
	left := len(r.views)
	r.mu.Unlock()
	_, curRows := r.buf.CurrentSize()
	if left == 0 || agreed.rows != pending || agreed.rows == curRows {
		r.noteResized()
		return
	}
	r.buf.SetSize(agreed.cols, pending)
	if err := r.tm().Resize(agreed.cols, pending); err != nil {
		log.Printf("[atrium] resize %s: %v", r.taskID, err)
	}
	r.noteResized()
	if r.onSized != nil {
		r.onSized(r.buf.CurrentSize())
	}
}

// sizeChanged returns a channel that closes the next time the pty changes
// size. Read the size from `buf.CurrentSize` once it does, and ask again.
func (r *runner) sizeChanged() <-chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.resized == nil {
		r.resized = make(chan struct{})
	}
	return r.resized
}

// noteResized wakes everybody waiting in `sizeChanged`.
func (r *runner) noteResized() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.resized != nil {
		close(r.resized)
	}
	r.resized = make(chan struct{})
}

// dropViewport forgets a viewer that has detached, and lets the pty follow the
// viewers left only when the viewer that left was the binding one.
func (r *runner) dropViewport(id any) {
	r.resizeMu.Lock()
	defer r.resizeMu.Unlock()
	r.mu.Lock()
	if r.views == nil {
		r.mu.Unlock()
		return
	}
	if _, had := r.views[id]; !had {
		r.mu.Unlock()
		return
	}
	delete(r.views, id)
	delete(r.viewSeq, id)
	agreed := r.agreedLocked()
	left := len(r.views)
	r.mu.Unlock()
	// NOT ONCE THE RUNNER HAS EXITED. A wind-down closes every viewer one at a
	// time, and following whichever is left resized a dead terminal and moved
	// the width the card is saved at to a viewer the session was not drawn
	// for. The next room then reopened the session at that width, and the
	// reprinted transcript came back composed for a width nobody had.
	select {
	case <-r.done:
		return
	default:
	}
	// Nothing to grow back to when the last viewer leaves. Resizing to zero
	// would be a resize to nothing, and the size a detached session keeps is
	// the one it had, which is what a runner reading it expects.
	if left == 0 {
		return
	}
	// The same guard as `setViewport`. A narrower viewer detaching leaves the
	// agreed size unchanged, so nothing resizes and no other viewer is churned.
	// Only the binding viewer's departure moves the pty, and the ring merges
	// the marks when nothing was drawn in between, so a popped window costs no
	// scrollback. A height it frees waits out the hold like any other.
	_ = r.applyViewport(agreed, false)
}

// touchViewport makes one viewer the active one, because its window just had focus or input, and moves the pty to
// its size. Two windows on one terminal then follow whichever the operator used last, and a window that is closed
// hands the size back to the one used before it. A viewer that has not said its size is ignored.
func (r *runner) touchViewport(id any) {
	// Every keystroke comes through here, so the common answer, already the active one, is taken without resizeMu.
	r.mu.Lock()
	already := r.activeSeq > 0 && r.viewSeq[id] == r.activeSeq
	r.mu.Unlock()
	if already {
		return
	}
	r.resizeMu.Lock()
	defer r.resizeMu.Unlock()
	r.mu.Lock()
	if _, ok := r.views[id]; !ok {
		r.mu.Unlock()
		return
	}
	if r.viewSeq == nil {
		r.viewSeq = map[any]uint64{}
	}
	if r.activeSeq > 0 && r.viewSeq[id] == r.activeSeq {
		r.mu.Unlock()
		return
	}
	r.activeSeq++
	r.viewSeq[id] = r.activeSeq
	agreed := r.agreedLocked()
	r.mu.Unlock()
	select {
	case <-r.done:
		return
	default:
	}
	_ = r.applyViewport(agreed, false)
	if r.onSized != nil {
		r.onSized(r.buf.CurrentSize())
	}
}

// agreedLocked is the size the pty runs at, with `r.mu` held. The viewer that last had focus or input sets it,
// whole. Until some viewer has, which is every board that does not send `focus`, it is `agreedViewport`: the widest
// width and the shortest height.
func (r *runner) agreedLocked() viewport {
	var best any
	var bestSeq uint64
	for id, seq := range r.viewSeq {
		if _, ok := r.views[id]; ok && seq > bestSeq {
			best, bestSeq = id, seq
		}
	}
	if bestSeq == 0 {
		return agreedViewport(r.views)
	}
	return r.views[best]
}

// agreedViewport is the size the pty runs at: the widest viewer's width and
// the shortest viewer's height. See the block above `viewport`.
func agreedViewport(all map[any]viewport) viewport {
	out := viewport{}
	for _, v := range all {
		if v.cols > out.cols {
			out.cols = v.cols
		}
		if out.rows == 0 || v.rows < out.rows {
			out.rows = v.rows
		}
	}
	return out
}

// subscribe returns the retained output plus a channel of everything after it.
//
// `widths` is every width the backlog was composed at, oldest first, and
// `wantCols` is the width the terminal is at now. A caller with more than one
// width, or one that is not `wantCols`, is holding output that will not land
// where it was drawn to: see `attach.go`, which says so on screen.
//
// Snapshot and subscription are taken together under the one lock, so a chunk
// arriving between them can neither be lost nor sent twice.
func (r *runner) subscribe() (backlog []byte, widths []int, wantCols int, wrapped bool, updates chan []byte) {
	backlog, cuts, _, wantCols, wrapped, updates := r.subscribeSized()
	for _, c := range cuts {
		widths = append(widths, c.Cols)
	}
	return backlog, widths, wantCols, wrapped, updates
}

// subscribeSized is subscribe, plus the height the buffer was drawn at, which
// the replay needs to build a grid the right shape and nothing else wants, and
// the widths as cuts into the backlog, so each run replays at its own width.
func (r *runner) subscribeSized() (backlog []byte, cuts []screen.SizeCut, rows, wantCols int, wrapped bool, updates chan []byte) {
	ch := make(chan []byte, 64)
	r.mu.Lock()
	defer r.mu.Unlock()
	cols := r.buf.CurrentWidth()
	buf, cuts, rows, wrapped := r.buf.ReplayCuts()
	// THIS PROCESS ONLY. What the card held before the restart is joined on by
	// the attach, not here, cut where the resumed runner's reprint picks it up
	// so the recent part is not shown twice. See `runner.withCarried`.
	select {
	case <-r.done:
		close(ch)
		return buf, cuts, rows, cols, wrapped, ch
	default:
	}
	r.watchers[ch] = struct{}{}
	return buf, cuts, rows, cols, wrapped, ch
}

func (r *runner) unsubscribe(ch chan []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.watchers[ch]; ok {
		delete(r.watchers, ch)
		close(ch)
	}
}

// fanout hands a chunk to every attacher. A slow attacher is dropped rather
// than allowed to block, because a blocked reader would eventually stall the
// runner itself.
func (r *runner) fanout(chunk []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fanoutLocked(chunk)
}

// fanoutLocked is fanout with r.mu already held by the caller. The pty reader
// takes r.mu across the ring Write AND the fanout, so a subscribe cannot land
// between the two: without that the snapshot includes a chunk that the fanout
// then delivers on the new watcher's channel too, and the attach shows the
// same bytes twice. That is the "banner appears eleven times" and the
// "auto mode on" status line rendered twice one under the other.
func (r *runner) fanoutLocked(chunk []byte) {
	for ch := range r.watchers {
		cp := make([]byte, len(chunk))
		copy(cp, chunk)
		select {
		case ch <- cp:
		default:
			// Dropped output reads as lag too: the echo never arrives and the
			// screen only catches up on the next repaint.
			if inputlag.On() {
				inputlag.Logf("room %s out: attacher %d chunks behind, %d bytes dropped",
					r.taskID, len(ch), len(chunk))
			}
		}
	}
}

// deliverOutput is one chunk of pty output landing on the ring AND on every
// attached watcher, as one indivisible step. The pty readers in supervisor.go
// and shell.go both call this so neither drifts back to the two-lock pattern
// that leaked chunks into both the backlog and the live channel. See
// fanoutLocked.
func (r *runner) deliverOutput(chunk []byte) {
	if len(chunk) == 0 {
		return
	}
	t0 := lagStart()
	if !t0.IsZero() {
		r.lagRead.Store(t0.UnixNano())
	}
	r.mu.Lock()
	r.outputLocked(chunk)
	r.mu.Unlock()
	r.lastOut.Store(time.Now().UnixNano())
	if w := r.wake.Load(); w != nil {
		(*w)("output")
	}
	r.lagFanout(t0, len(chunk))
}

// isClearCommand is whether a typed line is the session's `/clear`, with or
// without the bracketed paste atrium wraps its own text in.
func isClearCommand(s string) bool {
	s = strings.TrimPrefix(s, "\x1b[200~")
	s = strings.TrimSuffix(s, "\x1b[201~")
	return strings.TrimSpace(s) == cycle.NewContextClearCommand
}

// markClear writes the clear mark into the output stream: the ring, so every
// replay carries it, and every attached viewer, so a live one acts on it at the
// same byte. Called at the moment atrium knows a session is about to be cleared,
// which is when it types `/clear` itself or sees the operator submit one.
//
// NOT `deliverOutput`, because the runner did not say this: it must not move the
// idle clock or wake the waiters that read output as the session being alive.
// See `clearMarkOSC` for why it exists and why an older board is unharmed.
//
// The mark is only written between the runner's escape sequences. If the stream is mid-sequence, or mid UTF-8
// character, it is held and goes out right after the byte that ends it. A stream that stops or never ends the
// sequence cannot hold it for good: see `markHoldBytes` and `markHoldTime`.
func (r *runner) markClear() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.esc.Ground() {
		r.emitMarkLocked()
		return
	}
	if r.markPending {
		return
	}
	r.markPending, r.markHeld = true, 0
	after := r.afterFunc
	if after == nil {
		after = time.AfterFunc
	}
	r.markTimer = after(screen.MarkHoldTime, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.markPending {
			r.emitMarkLocked()
		}
	})
}

func (r *runner) emitMarkLocked() {
	r.markPending = false
	if r.markTimer != nil {
		r.markTimer.Stop()
		r.markTimer = nil
	}
	_, _ = r.buf.Write([]byte(screen.ClearMarkOSC))
	r.fanoutLocked([]byte(screen.ClearMarkOSC))
	// Under a pty host the host's ring holds only what the pty wrote, so a re-adopt would replay it without the mark.
	// Tell the host the offset of the stream the mark sits at: smaller than keeping the bytes in its ring, which
	// would move every offset the cuts and a reattach count in. Off the lock, since it is a round trip.
	if ht := hostOf(r); ht != nil {
		at := ht.base + r.fed
		go func() { _ = ht.cl.Mark(ht.runID, at) }()
	}
}

// outputLocked is the ring write and fanout of one runner chunk, with r.mu held, and it keeps the escape state. A
// held mark is written at the first ground point inside the chunk, so the chunk is split there.
func (r *runner) outputLocked(chunk []byte) {
	if r.markPending {
		if i := r.esc.FeedUntilGround(chunk); i >= 0 {
			r.writeLocked(chunk[:i])
			r.emitMarkLocked()
			chunk = chunk[i:]
		} else {
			r.writeLocked(chunk)
			if r.markHeld += len(chunk); r.markHeld >= screen.MarkHoldBytes {
				r.emitMarkLocked()
			}
			return
		}
	}
	for _, c := range chunk {
		r.esc.Feed(c)
	}
	r.writeLocked(chunk)
}

func (r *runner) writeLocked(chunk []byte) {
	if len(chunk) == 0 {
		return
	}
	r.fed += int64(len(chunk))
	// A /clear sends ESC[3J, which would erase the history the ring and every pane keep. Dropped here, once, for both.
	chunk = bytes.ReplaceAll(chunk, []byte("\x1b[3J"), nil)
	_, _ = r.buf.Write(chunk)
	r.fanoutLocked(chunk)
}

// SHARED MULTI-PANE INPUT, and it is OFF by default. See
// `docs/terminal/multi-pane-input-design.md`.
//
// The panes already share one pty and one output stream, so a peer sees
// anything the RUNNER draws. What it does not see is a line still being typed:
// a raw-mode app repaints its own input line for the pane that is typing and
// emits nothing broadcastable until submit. This mirrors those keystrokes to
// the other panes so all of them show what any pane is typing.
//
// PER RUNNER, NOT PER VIEWER, because the hazard it guards against is a
// property of the runner. In cooked mode, or under any app that echoes its
// input back to the output stream, the typed byte already reaches every pane
// through `fanout`. Echo it again on top and each peer shows it twice, so a
// bare shell would double every character. The operator turns this on for a
// terminal they know is a raw-mode agent, and it covers every pane on it.
func (r *runner) setEchoPeers(on bool) {
	r.echoPeers.Store(on)
}

// echoToPeers mirrors one pane's keystrokes, display-only, to the OTHER panes.
//
// A DISPLAY ECHO AND NOTHING ELSE. The bytes still reach the pty exactly once,
// through the single `Write` the attach reader already makes. This never calls
// `Write` and never touches the pty, so turning the mode on cannot double what
// the app receives, only what peers see.
//
// `self` is the writer's own output channel, skipped because that pane already
// shows its own typing: the app it is talking to repaints the line there. Every
// other watcher is a peer and gets the bytes. A nil `self`, which is a keystroke
// that somehow arrived before this attach subscribed, excludes nobody, and that
// is correct: the writer is not yet a watcher, so there is no pane to double.
//
// A no-op unless the mode is on, so the default costs one lock and a bool.
func (r *runner) echoToPeers(chunk []byte, self chan []byte) {
	if len(chunk) == 0 {
		return
	}
	// The OFF check first and WITHOUT r.mu, so the default path off every
	// keystroke is one atomic load. Only when the mode is on does this take r.mu,
	// which it must to read the watcher set. See the echoPeers struct note.
	if !r.echoPeers.Load() {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for ch := range r.watchers {
		if ch == self {
			continue
		}
		cp := make([]byte, len(chunk))
		copy(cp, chunk)
		select {
		case ch <- cp:
		default:
		}
	}
}

func (r *runner) closeWatchers() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for ch := range r.watchers {
		close(ch)
		delete(r.watchers, ch)
	}
}

// supervisor holds every runner atrium owns.
//
// TWO MAPS, BOTH KEYED BY CARD, and keeping them apart is deliberate. `runners`
// is the process doing the work: the reaper asks the operating system about it,
// the park tells it to stop, shelving refuses on its behalf, and its exit files
// the card as dead. `shells` is the plain shell an operator may open beside a
// wedged agent, which is none of those things.
//
// Folding a shell into `runners` puts it in front of every one of those
// callers, which all say `get(taskID)` and mean the runner, and the first
// consequence is a card filed as dead when somebody closes a shell. See
// `shell.go`.
type supervisor struct {
	mu      sync.Mutex
	runners map[string]*runner
	shells  map[string]*runner
	// claimed is every card that has already been offered the scrollback the
	// last daemon left for it. See `adoptCarryover`: the offer is made once
	// per card per daemon, and this is the record of it having been made,
	// which has to outlive the runner that took it.
	claimed map[string]bool
}

func newSupervisor() *supervisor {
	return &supervisor{
		runners: map[string]*runner{}, shells: map[string]*runner{},
		claimed: map[string]bool{},
	}
}

// claimCarry answers true exactly once per card.
func (s *supervisor) claimCarry(taskID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.claimed[taskID] {
		return false
	}
	s.claimed[taskID] = true
	return true
}

// releaseCarry lets the card's next runner take the file a clean stop just wrote for it.
func (s *supervisor) releaseCarry(taskID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.claimed, taskID)
}

func (s *supervisor) get(taskID string) *runner {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.runners[taskID]
}

// has is `get` for callers that only want the question answered, so they do
// not hold a runner they have no business writing to.
func (s *supervisor) has(taskID string) bool { return s.get(taskID) != nil }

func (s *supervisor) add(r *runner) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runners[r.taskID] = r
}

func (s *supervisor) remove(taskID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.runners, taskID)
}

// ringCount is how many scrollback rings are live, counted separately because
// they are two different reasons for the same allocation: a runner atrium
// owns, and a shell somebody opened beside one.
func (s *supervisor) ringCount() (runners, shells int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.runners), len(s.shells)
}

func (s *supervisor) all() []*runner {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*runner, 0, len(s.runners))
	for _, r := range s.runners {
		out = append(out, r)
	}
	return out
}

// The size a terminal is opened at, before anybody has attached to it.
//
// CHOSEN RATHER THAN INHERITED. A pseudo terminal opens at whatever its
// platform defaults to, which on Windows is eighty by twenty five. A session
// launched with nobody watching then composes an hour of output for a width
// nothing in atrium ever recorded, and the whole point of keeping the width
// with the bytes is that the first byte's width is known.
//
// Wide rather than narrow, because a browser pane on an ordinary screen is
// nearer a hundred and twenty columns than eighty, and output survives a
// later attach only when the two agree.
const (
	launchCols = 120
	launchRows = 30
)

// launchWidthFor is the width to open THIS CARD's terminal at.
//
// THE WIDTH IT WAS LAST AT, and falling back to `launchCols` for a card that
// has never had one. This is worth more than it looks.
//
// A fixed launch width means every restart injects a stretch of output drawn
// for a terminal nobody is sitting at. The session comes up at a hundred and
// twenty columns, draws its resumed conversation there, and a browser attaches
// a second later and resizes it to whatever the window really is. The
// scrollback then holds two hundred and forty seven columns, then a hundred
// and twenty, then two hundred and forty seven again, once per restart, and
// the middle stretch has hard line breaks a third of the way across.
//
// Flattening the replay cannot undo that. A cursor move can be dropped, a line
// break that is already in the bytes cannot, so the only fix is not to produce
// it: come up at the width the window was, and the resize a moment later is
// not a change at all. See `ringBuffer.SetWidth`, which then merges the two
// marks and leaves one run.
//
// Read off the card, written there at the wind-down. It lived in the
// scrollback carryover's header for one afternoon, which was convenient right
// up until the carryover stopped being replayed automatically: a width that
// only exists inside a file nobody reads by default is a width that quietly
// stops working.
//
// The height comes with it now, and a card with no size of its own takes the
// room's. See `launchSizeFor`.
func (d *Daemon) launchWidthFor(taskID string) int {
	cols, _ := d.launchSizeFor(taskID)
	return cols
}

// sizeAtLaunch puts a freshly opened terminal at the size this card was last
// looked at, or the room's, or the launch default.
//
// A refusal is not worth failing a launch over: the terminal still works at
// whatever size it opened with, and the first viewer to attach resizes it.
func sizeAtLaunch(p pty.Pty, cols, rows int) {
	if err := p.Resize(cols, rows); err != nil {
		log.Printf("[atrium] could not set the launch terminal size: %v", err)
	}
}

// launchSpec is enough to start the same runner again without its resume.
//
// Held so a stale resume id can be retried as a fresh start rather than
// reaching the board as a dead card. Only the fields spawnPTY needs.
type launchSpec struct {
	cmd  string
	args []string
	cwd  string
	env  []string
}

// declareATerminal says what the pseudo terminal atrium just opened is.
//
// ── why this is not guesswork ────────────────────────────
//
// Programs decide whether to emit colour by reading `TERM` and `COLORTERM`.
// Without them, claude prints its banner in plain white and a board full of
// agents looks broken in a way nobody can trace: the palette is right, the
// theme is right, and the child simply decided not to use them.
//
// It cost nothing while atrium was always started from a terminal, because
// the child inherited that terminal's markers. It stops being free the moment
// the daemon is started by anything else -- a service, a scheduled task, a
// detached process, a room dialling a hub -- and the failure is silent.
//
// ── what is declared ─────────────────────────────────────
//
// `xterm-256color`, because the far end is xterm.js and that is what it is.
// `truecolor` for `COLORTERM`, because xterm.js renders 24 bit colour and
// claude's own banner is a 24 bit orange.
//
// ANYTHING ALREADY SET WINS. A harness row naming a `TERM` is somebody saying
// they know better about their own runner, and this is a default rather than
// a policy.
func declareATerminal(env []string) []string {
	has := func(key string) bool {
		for _, kv := range env {
			if i := strings.Index(kv, "="); i > 0 && strings.EqualFold(kv[:i], key) {
				return true
			}
		}
		return false
	}
	out := env
	if !has("TERM") {
		out = append(out, "TERM=xterm-256color")
	}
	if !has("COLORTERM") {
		out = append(out, "COLORTERM=truecolor")
	}
	// AND THE ONE NODE ACTUALLY READS.
	//
	// `TERM` and `COLORTERM` are the unix answer and most things honour them.
	// Node does not: its `supports-color` asks whether stdout is a TTY, and
	// under a daemon started detached with its own output redirected to a file
	// that check comes back false even though the CHILD is on a pseudo
	// terminal this process opened. Claude Code is Node, which is why its
	// banner came out white while everything else about the terminal was
	// right.
	//
	// `3` is truecolor, matching COLORTERM, because the far end is xterm.js.
	//
	// This is a claim about the child and not about atrium: it is only ever
	// set for a runner atrium is putting ON A PSEUDO TERMINAL, where "is this
	// a terminal" has one correct answer and it is yes. Window-mode launches
	// never reach here.
	if !has("FORCE_COLOR") {
		out = append(out, "FORCE_COLOR=3")
	}
	return out
}

// notOnPath says how to pick up a runner installed somewhere only a new room process would look.
func notOnPath(cmdName string, err error) error {
	return fmt.Errorf("%s is not on PATH: %w. if it was installed after the room started, restart the room: "+
		"`atrium stop`, then `atrium run`", cmdName, err)
}

// spawnPTY starts a runner under a pseudo terminal and returns its pid.
func (d *Daemon) spawnPTY(taskID, cmdName string, args []string, cwd string, env []string) (int, error) {
	return d.spawnPTYResume(taskID, cmdName, args, cwd, env, false, nil)
}

// spawnPTYResume is spawnPTY, told whether this launch used a resume id and
// what to run instead if that turns out to be stale.
func (d *Daemon) spawnPTYResume(taskID, cmdName string, args []string, cwd string, env []string,
	resumed bool, fresh *launchSpec) (int, error) {
	r, err := d.spawnPTYRunner(taskID, cmdName, args, cwd, env, resumed, fresh)
	if err != nil {
		return 0, err
	}
	return r.pid, nil
}

// spawnPTYRunner is spawnPTYResume that hands back the runner it started. A launch
// settles on that handle: a runner that dies at once is already out of the
// supervisor by the time a lookup by card id runs, and the lookup would call it
// alive.
func (d *Daemon) spawnPTYRunner(taskID, cmdName string, args []string, cwd string, env []string,
	resumed bool, fresh *launchSpec) (*runner, error) {
	// Resolve on PATH before setting a working directory. go-pty resolves the
	// command relative to Dir, so a bare `claude` or `cmd.exe` would be looked
	// for inside the repo being worked in and reported as missing.
	cmdName, args = d.hk.agentSpawn(cmdName, args)
	resolved, err := userenv.LookPath(cmdName)
	if err != nil {
		return nil, notOnPath(cmdName, err)
	}
	if resolved, args, err = viaShellIfScript(resolved, args); err != nil {
		return nil, err
	}

	// The width this card was last looked at, so a reopened session draws its
	// first screen for the window it is about to appear in. See
	// `launchWidthFor`: a fixed width here put a stretch of narrow output into
	// the scrollback on every single restart.
	//
	// Never under the floor, so a card last looked at on a phone does not
	// reopen narrow. See `api.SettingTerminalMinCols`.
	cols, rows := d.launchSizeFor(taskID)
	cols = max(cols, api.TerminalMinCols(d.st))
	// ATRIUM MADE THIS TERMINAL, SO ATRIUM SAYS WHAT IT IS.
	//
	// A program decides whether to use colour by reading the environment, and
	// until now that environment was whatever the DAEMON happened to be started
	// with. Started from a terminal it carried the terminal's markers and
	// everything was in colour; started from a service, a scheduled task or a
	// detached process it carried none, and every agent came out monochrome for
	// a reason nobody could see from the board.
	//
	// That is a bad thing to leave to chance: the child is on a pseudo terminal
	// this process opened, and whether it is a terminal is not in doubt.
	t, err := d.startTerm(taskID, store.RunKindRunner, cmdName, resolved, args, cwd, declareATerminal(env), cols, rows)
	if err != nil {
		return nil, err
	}
	// The host assigns its own run id, and it is the one the host is addressed by.
	runID := store.NewRunID()
	if ht, ok := t.(*hostTerm); ok {
		runID = ht.runID
	}

	r := &runner{
		taskID: taskID, started: time.Now(),
		pid:     t.Pid(),
		runID:   runID,
		resumed: resumed,
		dir:     cwd,
		spec:    fresh,
		// The same height the pty was just opened at. Guessing it later means
		// a screen model replaying this buffer builds the wrong sized grid,
		// and a grid that is too tall keeps rows that should have scrolled
		// into history until a repaint overwrites them.
		buf:      newRingSized(api.ScrollbackBytes(d.st), cols, rows),
		watchers: map[chan []byte]struct{}{},
		done:     make(chan struct{}),
		onSized:  d.noteRoomSize,
	}
	r.adopt(t)
	// BEFORE `add`, which is the moment an attach can find this runner. A
	// viewer that arrived between the two would be sent the new terminal's
	// first bytes and nothing before them, which is the bug being fixed.
	if t, err := d.st.Get(taskID); err == nil {
		r.line.escClears = screen.ClearsOnEsc(t.Runner)
		r.plainBanner = screen.ReadsSGRAsMouse(t.Runner)
	}
	d.adoptCarryover(r)
	// DURABLE BEFORE THE LAUNCH COUNTS AS COMPLETE. See `recordRun`.
	d.recordRun(r, store.RunKindRunner)
	d.sup.add(r)
	d.noteOpen(taskID)

	// A card that was lent out gets its address back the moment it has a
	// terminal to serve. Cheap and silent for the overwhelming majority that
	// were never shared, which is why it can sit on the path every runner
	// takes rather than being remembered at each of the several places one
	// starts.
	d.EnsureCardShare(taskID)

	// EVERY BYTE THE PTY PRODUCES, TO A FILE, BEFORE ANYTHING HERE TOUCHES IT.
	//
	// Off unless `ATRIUM_TAP_DIR` names a directory. The question it answers
	// cannot be answered anywhere else: when text a runner clearly printed is
	// missing from the pane, the ring, the collapse, the replay and the
	// renderer are all suspects, and so is the runner never having printed it.
	// A tap ahead of all of them splits that in one read.
	//
	// Append-only, unbounded, and never cleaned up. It is an instrument, not a
	// feature: a busy session writes megabytes an hour and that is the
	// operator's to manage. A failure to open it is logged and ignored,
	// because a diagnostic that can stop a runner starting is worse than no
	// diagnostic.
	var tap *os.File
	if dir := strings.TrimSpace(os.Getenv("ATRIUM_TAP_DIR")); dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			log.Printf("[atrium] tap dir %s: %v", dir, err)
		} else if f, err := os.OpenFile(filepath.Join(dir, taskID+".tap"),
			os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err != nil {
			log.Printf("[atrium] tap for %s: %v", taskID, err)
		} else {
			tap = f
			log.Printf("[atrium] tapping %s to %s", taskID, f.Name())
		}
	}

	// One reader owns the pty. Everything else subscribes to it.
	go func() {
		if tap != nil {
			defer tap.Close()
		}
		chunk := make([]byte, 8192)
		for {
			n, err := t.Read(chunk)
			if n > 0 {
				// FIRST, so the tap holds what arrived even if everything
				// below this line is wrong.
				if tap != nil {
					_, _ = tap.Write(chunk[:n])
				}
				r.deliverOutput(chunk[:n])
			}
			if err != nil {
				if err != io.EOF {
					log.Printf("[atrium] %s output ended: %v", taskID, err)
				}
				return
			}
		}
	}()

	d.goAwaitExit(r)

	// The room announces the session starting, so the hub's audit log carries a
	// line the hub could not derive on its own. Best effort and after the runner
	// is really up, so a failed start never reads as one that began. See
	// lifecycle.go.
	runner := cmdName
	if t, err := d.st.Get(taskID); err == nil && t.Runner != "" {
		runner = t.Runner
	}
	d.EmitLifecycle("session-start", roomconf.LifecycleStart(d.TaskTitle(taskID), runner, resumed))

	return r, nil
}

// goAwaitExit runs awaitExit and counts it in d.exits. A runner under a pty host is not counted: it is meant to
// outlive this daemon, so its exit is not something the daemon's close can wait for.
func (d *Daemon) goAwaitExit(r *runner) {
	if hostOf(r) != nil {
		go d.awaitExit(r)
		return
	}
	d.exits.Add(1)
	go func() {
		defer d.exits.Done()
		d.awaitExit(r)
	}()
}

// awaitExit waits for the runner to end, does what only a live runner can, and
// hands the rest to `fileExit`.
func (d *Daemon) awaitExit(r *runner) {
	pid := r.tm().Pid()
	code := r.tm().Wait()
	lived := time.Since(r.started)
	r.exitOnce.Do(func() { close(r.done) })
	r.closeWatchers()
	// Read before the terminal closes. For a runner that dies on startup this
	// text is the reason, and the only copy of it.
	//
	// A BOUNDED READ. This asked for the whole ring, which at the scrollback
	// ceiling is half a gigabyte copied to find twelve lines, and then copied
	// twice more by `lastOutput`. See `ringBuffer.Tail`.
	tail := lastOutput(r.buf.Tail(tailBytes), 12)
	r.closePTY()
	// Only if it is still this runner: a late exit must not remove a newer start's entry.
	d.sup.removeRunner(r)
	d.landed.exited(r.taskID, time.Now())
	// The process is gone, so nothing it was doing is still true. That includes
	// a message held for its terminal: the retry is dropped now rather than at a
	// backoff tick hours out, and the message stays queued for a resumed
	// session's hooks.
	if d.pending != nil {
		d.pending.drop(r.taskID)
	}
	turns := d.act.turnsBegun(r.taskID)
	d.act.forget(r.taskID)

	// The link to the host ended and no exit was seen, so nothing is known to have exited. The process is
	// still there, and the next daemon that reattaches files whatever happened.
	ht := hostOf(r)
	if ht != nil && ht.Lost() {
		log.Printf("[atrium] lost the pty host link for %s, its runner may still be running", r.taskID)
		return
	}
	// Kept on disk so the dead pane can still show it, bounded by the scrollback setting.
	d.saveCarryover([]*runner{r})
	reapLeft(pid, r.started)
	// The runner is gone, and so is its right to push. Unless a newer start of the same card has already taken over:
	// its token was minted after this one's runner began, and is not this exit's to revoke.
	if d.sup.get(r.taskID) == nil {
		d.RevokeHubGit(r.taskID, r.started)
	}
	ck, cb := r.endCause()
	exitEvent(pid, code, ck, cb)
	_, err := d.fileExitChecked(runExit{
		taskID: r.taskID, runID: r.runID, code: code, tail: tail, lived: lived,
		resumed: r.resumed, spec: r.spec, cause: ck, causeBy: cb, leaving: r.leaving.Load(),
		turns: turns,
	})
	// Collected only after the filing committed. Ahead of it, a crash would lose an exit nobody had recorded.
	if ht != nil && err == nil {
		if cerr := ht.Collect(); cerr != nil {
			log.Printf("[atrium] collect run %s: %v", r.runID, cerr)
		}
	}
}

// runExit is one runner's end, as much as filing it needs to know.
//
// NO `*runner` IN IT, on purpose. The exit of a terminal a host kept for a
// daemon that was not there arrives with no runner at all, only what the host
// listed, and it has to file the same way.
type runExit struct {
	taskID string
	// runID is which START ended. An exit of a later start is never taken for an
	// earlier one, because the pair is the key. See store.FileExit.
	runID string
	code  int
	// tail is the last of its output, read before the terminal closed.
	tail  string
	lived time.Duration
	// resumed and spec say whether this start asked for a resume and what to run
	// instead. Nil spec means there is no fresh start to fall back to.
	resumed bool
	spec    *launchSpec
	// superseded says the card has a different, live runner now, so this end is filed as history only. See
	// reattachRuns.
	superseded bool
	// cause is why atrium ended the run, when it did. See runner.cause.
	cause, causeBy string
	// leaving is atrium typing the exit itself (windDown), which is not the session quitting on purpose.
	leaving bool
	// turns is how many turns the runner began before it ended.
	turns int
}

// selfUpdateWindow is how long a resumed codex may run, with no turn begun, and still be taken as having exited to
// update itself. The update prompt is answered inside it.
const selfUpdateWindow = 3 * time.Minute

// exitedToUpdate is whether a resumed codex quit cleanly, unasked and unprompted, soon after it started: it updates
// itself from its first screen and exits 0, leaving the card dead on a conversation nobody ended.
func (d *Daemon) exitedToUpdate(x runExit) bool {
	if !x.resumed || x.code != 0 || x.cause != "" || x.leaving || x.turns > 0 || x.lived >= selfUpdateWindow ||
		d.windingDown.Load() {
		return false
	}
	t, err := d.st.Get(x.taskID)
	return err == nil && strings.HasPrefix(t.Runner, "codex")
}

// fileExit records a runner's end and marks its card dead, AT MOST ONCE per
// (task_id, run_id). A second call for the same pair does nothing and reports
// false, so a crash between filing and whatever comes next can be repeated
// safely.
//
// What is claimed atomically is the run's mark, the startup-failure `why` and
// the `exited` event. The rest (the lifecycle line, the resume retry, the dead
// status) follows only for the call that claimed it.
func (d *Daemon) fileExit(x runExit) bool {
	filed, _ := d.fileExitChecked(x)
	return filed
}

// fileExitChecked is fileExit that also says whether the filing itself failed. A host's terminal is collected only
// when it did not: collecting is the host forgetting the exit, and it must not forget one that was never recorded.
func (d *Daemon) fileExitChecked(x runExit) (bool, error) {
	code, lived, tail := x.code, x.lived, x.tail
	payload := map[string]any{
		"exit_code": code, "by": "supervisor",
		"ran_for": lived.Round(time.Millisecond).String(),
	}
	if x.cause != "" {
		payload["cause"], payload["cause_by"] = x.cause, x.causeBy
	}
	// A runner that lasted seconds did no work, so its last output is a failure
	// message. One that ran for an hour ended for reasons its final twelve
	// lines do not explain.
	why := ""
	if lived < startupFailureWindow && tail != "" {
		payload["output"] = tail
		// Not on a card that has a newer run alive: it did not fail to start, its old start did. Nor on one atrium ended.
		if !x.superseded && x.cause == "" {
			why = "failed to start: " + small.FirstLine(tail)
		}
	}
	filed, err := d.st.FileExit(store.ExitFiling{
		TaskID: x.taskID, RunID: x.runID, Kind: store.RunKindRunner, Payload: payload, Why: why,
	})
	if err != nil {
		// Carried on as filed, as it always was: a store that failed here halts
		// itself, and the run is left unmarked so the next daemon files it again.
		log.Printf("[atrium] record exit for %s: %v", x.taskID, err)
	} else if !filed {
		log.Printf("[atrium] exit of run %s for %s was already filed", x.runID, x.taskID)
		return false, nil
	}
	if x.superseded {
		// Filed and marked, and that is all. The card has a newer live runner, so this old end must not mark it
		// dead, retry a resume, or end a throwaway the live one is using.
		log.Printf("[atrium] run %s for %s ended earlier and the card has a newer runner, filed as history",
			x.runID, x.taskID)
		return true, err
	}
	// A clean exit nobody asked for is the session quitting on purpose. A kill, a crash or a reboot ends non-zero
	// and stays live, to come back, and so does an exit atrium typed, as a wind-down does.
	updated := d.exitedToUpdate(x)
	if code == 0 && x.cause == "" && !x.leaving && !d.windingDown.Load() && !updated {
		if err := d.st.ClearLive(x.taskID); err != nil {
			log.Printf("[atrium] could not take %s off the live cards: %v", x.taskID, err)
		}
	}

	d.taskRunnerEnded(x)
	// The room announces the exit with its reason, which the hub cannot see: it
	// watches a card go dead, not why. See lifecycle.go.
	exitLine := fmt.Sprintf("%s exited with code %d after %s",
		d.TaskTitle(x.taskID), code, lived.Round(time.Millisecond))
	if lived < startupFailureWindow && tail != "" {
		exitLine += ", " + small.FirstLine(tail)
	}
	d.EmitLifecycle("session-exit", exitLine)
	// The runner's last turns, for a worker that has no Stop hook. See usage.go.
	d.recordUsage(x.taskID)

	// A resume that died on the way up gets one try as a fresh start.
	//
	// A resume id goes stale for ordinary reasons: the conversation was
	// archived, the runner's history was cleared, the directory moved. The
	// runner then exits in about a second saying so, and the operator asked
	// for a terminal and got a dead card. Starting fresh is what they meant:
	// resume this work IF YOU CAN.
	//
	// Bounded to one attempt, and only when the failure looks like startup:
	// a runner that ran for an hour and exited non-zero is a session that
	// ended, and restarting that would be a loop that reopens a terminal
	// somebody deliberately closed.
	if x.resumed && x.spec != nil && code != 0 && lived < startupFailureWindow {
		log.Printf("[atrium] %s could not resume, starting it fresh: %s",
			x.taskID, small.FirstLine(tail))
		if err := d.st.AppendEvent(x.taskID, store.EventLaunched, map[string]any{
			"by": "supervisor", "retried": "without the stored resume id",
			"because": small.FirstLine(tail),
		}); err != nil {
			log.Printf("[atrium] record retry for %s: %v", x.taskID, err)
		}
		// The stored id is known bad. Left in place it would be tried again on
		// the next start, which is the same failure tomorrow.
		if err := d.st.ClearResumeID(x.taskID); err != nil {
			log.Printf("[atrium] clear stale resume for %s: %v", x.taskID, err)
		}
		if err := d.st.SetWhy(x.taskID, ""); err != nil {
			log.Printf("[atrium] clear why for %s: %v", x.taskID, err)
		}
		if t, err := d.st.Get(x.taskID); err == nil {
			d.startedFresh(t, "the runner could not resume it: "+small.FirstLine(tail))
		}
		if _, err := d.spawnPTY(x.taskID, x.spec.cmd, x.spec.args, x.spec.cwd, x.spec.env); err != nil {
			log.Printf("[atrium] fresh start for %s failed too: %v", x.taskID, err)
		} else {
			d.Publish(x.taskID)
			return true, err
		}
	}

	if updated {
		log.Printf("[atrium] %s exited 0 after %s with no turn, which is codex updating itself: resuming it once",
			x.taskID, lived.Round(time.Second))
		if err := d.st.AppendEvent(x.taskID, store.EventLaunched, map[string]any{
			"by": "supervisor", "retried": "after codex updated itself",
		}); err != nil {
			log.Printf("[atrium] record update resume for %s: %v", x.taskID, err)
		}
		if t, err := d.st.Get(x.taskID); err == nil {
			d.settle.expect([]string{t.ID})
			go func() {
				_, err := d.Launch(d.reopenRequest(t))
				d.settle.arrived(t.ID)
				if err != nil {
					d.reopenFailed(t.ID, err)
				}
			}()
			d.Publish(x.taskID)
			return true, nil
		}
	}

	// A card put down by hand stays where it was put.
	if t, err := d.st.Get(x.taskID); err == nil &&
		t.Status != store.StatusPaused && t.Status != store.StatusDone && !small.IsParked(t) {
		if err := d.st.SetStatus(x.taskID, store.StatusDead); err != nil {
			log.Printf("[atrium] status after exit for %s: %v", x.taskID, err)
		}
	}
	d.Publish(x.taskID)
	log.Printf("[atrium] supervised runner for %s exited with %d", x.taskID, code)

	// Clean up throwaways after waiting for the process, when its working
	// directory is no longer in use. All exit paths reach here. See throwaway.go.
	d.endThrowaway(x.taskID)
	return true, err
}

// stopSupervised gives every owned runner a chance to finish, then closes its
// terminal.
//
// A runner in the middle of writing a file deserves the chance to finish. It
// does not deserve to hold shutdown open indefinitely, so the wait is bounded
// and narrated, the same way the rest of shutdown is.
//
// A runner the pty host holds is left up unless the stop was asked to end runners (`atrium stop --runners`): the
// next daemon reattaches it, and nothing here is written for it, since it is not ending. Its card is not filed,
// carried over or put on the reopen list.
func (d *Daemon) stopSupervised(grace time.Duration) {
	live := d.stoppable(d.sup.all())
	if len(live) == 0 {
		return
	}
	log.Printf("[atrium] stopping %d supervised runner(s), up to %s each...", len(live), grace)
	// Ending and reopening a card is not activity, so its time stays put until a hook reports real work.
	held := make([]string, 0, len(live))
	for _, r := range live {
		held = append(held, r.taskID)
	}
	if err := d.st.HoldActivity(held); err != nil {
		log.Printf("[atrium] could not hold activity across the stop: %v", err)
	}

	var wg sync.WaitGroup
	for _, r := range live {
		wg.Add(1)
		r.noteCause(store.CauseShutdown, "")
		go func(r *runner) {
			defer wg.Done()
			windDown(r, grace, d.exitKeysFor(r.taskID), d.hk.windDownKeyGap)
		}(r)
	}
	wg.Wait()
	log.Printf("[atrium] all supervised runners stopped")

	// And their scrollback goes to disk. NOT REPLAYED AUTOMATICALLY any more,
	// but kept, because it is the only record of what was on screen and the
	// board can ask for it. See `carryover.go` for why the automatic replay
	// went away.
	//
	// AFTER the wind-down, so whatever a session said on its way out is in it,
	// and bounded by its own budget so it cannot extend a shutdown that is
	// already bounded and narrated.
	d.saveCarryover(live)
	// A room that stays up (a pty host restart) reopens these cards under the same daemon, so the claim made
	// when the old runner started would otherwise leave this file unread.
	for _, r := range live {
		d.sup.releaseCarry(r.taskID)
	}
	// WHICH TERMINALS WERE OPEN, so the next daemon opens them again. See
	// `reopen.go`.
	d.saveReopen(live)
	// AND HOW WIDE EACH ONE WAS, so the terminal that replaces it comes up the
	// size of the window it is about to appear in rather than at a fixed width
	// that something resizes a moment later. See `launchWidthFor`.
	for _, r := range live {
		if r == nil || r.buf == nil {
			continue
		}
		cols, rows := r.buf.CurrentSize()
		if err := d.st.SetLastSize(r.taskID, cols, rows); err != nil {
			log.Printf("[atrium] could not record the terminal size for %s: %v", r.taskID, err)
		}
	}
}

// stoppable is the runners this stop ends: all of them when it was asked to end runners, and otherwise only the
// ones the pty host does not hold, since those would not survive this process.
func (d *Daemon) stoppable(all []*runner) []*runner {
	if d.stopRunners.Load() {
		return all
	}
	out := all[:0:0]
	for _, r := range all {
		if hostOf(r) == nil {
			out = append(out, r)
		}
	}
	return out
}

// noteCause records why atrium is ending this runner. See runner.cause.
func (r *runner) noteCause(kind, by string) {
	if r == nil {
		return
	}
	r.causeMu.Lock()
	defer r.causeMu.Unlock()
	if r.cause == "" {
		r.cause, r.causeBy = kind, by
	}
}

// endCause is the cause noteCause recorded, if any.
func (r *runner) endCause() (kind, by string) {
	if r == nil {
		return "", ""
	}
	r.causeMu.Lock()
	defer r.causeMu.Unlock()
	return r.cause, r.causeBy
}

// stopOne winds a single runner down and waits for it. Returns whether atrium
// owned a runner for that card at all.
//
// Used by shelving, which stops a session without ending the work: the card and
// its resume id stay, so unshelving starts the same conversation again.
func (d *Daemon) stopOne(taskID string, grace time.Duration) bool {
	r := d.sup.get(taskID)
	if r == nil {
		return false
	}
	windDown(r, grace, d.exitKeysFor(taskID), d.hk.windDownKeyGap)
	return true
}

// exitKeysFor is how this card's runner is asked to exit.
//
// Per runner, because there is no common answer: a shell takes `exit`, claude
// takes control-d twice, ollama and codex take it once. Falls back to
// control-c then `exit`, which is what a shell understands and what atrium did
// before any of this was configurable.
func (d *Daemon) exitKeysFor(taskID string) [][]byte {
	fallback := [][]byte{{0x03}, []byte("exit\r\n")}
	t, err := d.st.Get(taskID)
	if err != nil || t.Runner == "" {
		return fallback
	}
	h, err := d.st.Harness(t.Runner)
	if err != nil {
		return fallback
	}
	if keys := h.ExitBytes(); len(keys) > 0 {
		return keys
	}
	return fallback
}

// windDownKeyGap is the moment each exit key is given to take effect before
// the next is sent. The daemon's hook carries it, so a test shortens its own.
const windDownKeyGap = 600 * time.Millisecond

// windDown asks a runner to stop, then insists.
//
// `keys` is the runner's own way of being asked, one write per keystroke,
// because two control-d presses are not the same to a program reading a
// terminal as one write of two bytes. Each is given a moment to take effect
// before the next, so a runner that quits on the first is never sent the rest.
//
// Only when all of them are ignored does the terminal close, and only after
// that is the process killed. An agent mid-turn may be part way through
// writing a file, and yanking its terminal away loses that.
func windDown(r *runner, grace time.Duration, keys [][]byte, keyGap time.Duration) {
	// A runner with no terminal has nothing to write to and nothing to close.
	// Guarded rather than assumed, because reaching this with a partial runner
	// would panic inside shutdown, which is the worst place to panic.
	if r == nil || r.tm() == nil {
		return
	}
	// ATRIUM TYPED THIS EXIT, so the session's end is not a person deciding. The
	// hook's /exit rule skips a runner marked here. See session.go.
	r.leaving.Store(true)
	for _, k := range keys {
		_ = r.Write(k)
		select {
		case <-r.done:
			log.Printf("[atrium] runner for %s exited when asked", r.taskID)
			return
		case <-time.After(keyGap):
		}
	}

	select {
	case <-r.done:
		log.Printf("[atrium] runner for %s exited cleanly", r.taskID)
		return
	case <-time.After(grace):
	}

	// It did not take the hint. Close the terminal, which most processes treat
	// as a hangup.
	log.Printf("[atrium] runner for %s did not exit in %s, closing its terminal", r.taskID, grace)
	r.closePTY()
	select {
	case <-r.done:
		log.Printf("[atrium] runner for %s stopped", r.taskID)
	case <-time.After(2 * time.Second):
		log.Printf("[atrium] runner for %s is still up, killing it", r.taskID)
		_ = r.tm().Kill()
		// Wait for the kill to actually take before returning, so a caller
		// that does not poll for the slot to clear can trust that the runner
		// is gone. StopRunner's RestartRunner caller polls waitRunnerGone and
		// was covered, but Shelve and exitRunner do not, and returning here
		// while r.done had not fired left the supervisor entry live under a
		// call that reported success. Bounded, because shutdown is bounded.
		select {
		case <-r.done:
			log.Printf("[atrium] runner for %s stopped after being killed", r.taskID)
		case <-time.After(2 * time.Second):
			log.Printf("[atrium] runner for %s did not exit even after a kill", r.taskID)
		}
	}
}

// agentSpawn is what a runner's command becomes just before it is started. The
// command itself in production. A test's TestMain swaps an agent for a shell, so
// no test can start a real runner that bills a model and runs the machine's own
// hooks (internal/testguard).
var agentSpawn = func(exe string, args []string) (string, []string) { return exe, args }

// exitEvent is the runner's end in the OS log, a warning when nobody asked for it and it did not exit clean.
func exitEvent(pid, code int, cause, by string) {
	reason := fmt.Sprintf("exit code %d", code)
	if cause != "" {
		reason = fmt.Sprintf("%s, exit code %d", cause, code)
	}
	if cause == "" && code != 0 {
		oslog.Warn("supervisor", "exit", pid, reason, by)
		return
	}
	oslog.Event("supervisor", "exit", pid, reason, by)
}

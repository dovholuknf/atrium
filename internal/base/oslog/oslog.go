// Package oslog sends the standard logger and slog to one file per process per day, warnings to the OS's own log,
// and reads the files back.
package oslog

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	LevelEnv = "ATRIUM_LOG_LEVEL"
	keepDays = 7
	dayMax   = 200 << 20
	totalMax = 1 << 30
	keptMax  = 20 << 20
	stamp    = "2006-01-02T15:04:05.000Z07:00"
)

var cur atomic.Pointer[out]

// kept is the files AppendKept opened. Any other stderr (launchd, a --detach room.log, a redirect) gets every line.
var kept sync.Map

// Setup sends the standard logger and slog's default to <dir>/<name>-YYYY-MM-DD.log at level (else $ATRIUM_LOG_LEVEL,
// else info), to stderr unless AppendKept opened it, and warnings and Event lines to the OS log. The returned func undoes
// it. A sink that cannot open or write is skipped: logging never stops a process.
func Setup(dir, name, level string) func() {
	prev, prevFlags, prevSlog := log.Writer(), log.Flags(), slog.Default()
	o := &out{min: ParseLevel(level)}
	if err := os.MkdirAll(dir, 0o700); err == nil {
		o.file = &dayFile{dir: dir, name: safeName(name), now: time.Now, max: dayMax, total: totalMax}
	}
	if _, ours := kept.Load(os.Stderr); !ours {
		o.tee = os.Stderr
	}
	o.sink = openSink()
	slog.SetDefault(slog.New(&handler{o: o}))
	cur.Store(o)
	return func() {
		cur.Store(nil)
		slog.SetDefault(prevSlog)
		log.SetOutput(prev)
		log.SetFlags(prevFlags)
		o.close()
	}
}

// ParseLevel is level as debug, info, warn or error, else $ATRIUM_LOG_LEVEL, else info.
func ParseLevel(level string) slog.Level {
	for _, s := range []string{level, os.Getenv(LevelEnv)} {
		var l slog.Level
		if s != "" && l.UnmarshalText([]byte(s)) == nil {
			return l
		}
	}
	return slog.LevelInfo
}

// Event logs one process lifecycle line at level info: what happened to which pid, why, and who asked.
func Event(component, what string, pid int, reason, by string) {
	event("info", component, what, pid, reason, by)
}

// Warn is Event for an end nobody asked for or that went wrong, so the OS log files it as a warning.
func Warn(component, what string, pid int, reason, by string) {
	event("warn", component, what, pid, reason, by)
}

func event(level, component, what string, pid int, reason, by string) {
	msg := fmt.Sprintf("[%s] %s pid=%d reason=%q by=%q level=%s", component, what, pid, reason, by, level)
	if o := cur.Load(); o != nil {
		o.emit(time.Now(), levelOf(msg), msg, true)
		return
	}
	log.Print(msg)
}

// Level is the level= field of a log line, info when it has none.
func Level(line string) string {
	i := strings.LastIndex(line, " level=")
	if i < 0 {
		return "info"
	}
	l := strings.TrimSpace(line[i+len(" level="):])
	switch l {
	case "warn", "error", "debug":
		return l
	}
	return "info"
}

func levelOf(msg string) slog.Level {
	switch Level(msg) {
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	case "debug":
		return slog.LevelDebug
	}
	return slog.LevelInfo
}

// out is where every line of the process goes, behind one lock.
type out struct {
	mu   sync.Mutex
	min  slog.Level
	file *dayFile
	tee  io.Writer
	sink sink
}

type sink interface {
	log(l slog.Level, msg string) error
	Close() error
}

func (o *out) emit(t time.Time, l slog.Level, text string, toOS bool) {
	if l < o.min {
		return
	}
	line := []byte(t.Format(stamp) + " " + l.String() + " " + text + "\n")
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.file != nil {
		o.file.write(line)
	}
	if o.tee != nil {
		_, _ = o.tee.Write(line)
	}
	if o.sink != nil && (toOS || l >= slog.LevelWarn) {
		_ = o.sink.log(l, text)
	}
}

func (o *out) close() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.file != nil {
		o.file.close()
	}
	if o.sink != nil {
		_ = o.sink.Close()
	}
}

// handler is slog's view of out. A log.Printf line arrives at info and takes the level its level= field names.
type handler struct {
	o      *out
	attrs  string
	prefix string
}

func (h *handler) Enabled(_ context.Context, l slog.Level) bool {
	return l >= h.o.min || l == slog.LevelInfo
}

func (h *handler) Handle(_ context.Context, r slog.Record) error {
	l := r.Level
	if l == slog.LevelInfo {
		l = levelOf(r.Message)
	}
	var b strings.Builder
	b.WriteString(r.Message)
	b.WriteString(h.attrs)
	r.Attrs(func(a slog.Attr) bool {
		writeAttr(&b, h.prefix, a)
		return true
	})
	t := r.Time
	if t.IsZero() {
		t = time.Now()
	}
	h.o.emit(t, l, b.String(), false)
	return nil
}

func (h *handler) WithAttrs(as []slog.Attr) slog.Handler {
	var b strings.Builder
	b.WriteString(h.attrs)
	for _, a := range as {
		writeAttr(&b, h.prefix, a)
	}
	return &handler{o: h.o, attrs: b.String(), prefix: h.prefix}
}

func (h *handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	return &handler{o: h.o, attrs: h.attrs, prefix: h.prefix + name + "."}
}

func writeAttr(b *strings.Builder, prefix string, a slog.Attr) {
	v := a.Value.Resolve()
	if v.Kind() == slog.KindGroup {
		p := prefix
		if a.Key != "" {
			p += a.Key + "."
		}
		for _, g := range v.Group() {
			writeAttr(b, p, g)
		}
		return
	}
	if a.Key == "" {
		return
	}
	s := v.String()
	if s == "" || strings.ContainsAny(s, " \t\r\n\"=") {
		s = strconv.Quote(s)
	}
	b.WriteString(" " + prefix + a.Key + "=" + s)
}

// dayFile appends to <dir>/<name>-YYYY-MM-DD.log, a new file at the first write of a new local day and
// <name>-YYYY-MM-DD.N.log past max bytes. Opening one deletes this name's files older than keepDays and, oldest
// first, those that would take this name past total. A failed write is dropped.
type dayFile struct {
	dir, name  string
	now        func() time.Time
	max, total int64
	f          *os.File
	day        string
	part       int
	size       int64
}

func (d *dayFile) write(p []byte) {
	t := d.now()
	day := t.Format("2006-01-02")
	if d.f != nil && (day != d.day || d.size > 0 && d.size+int64(len(p)) > d.max) {
		d.close()
		if day == d.day {
			d.part++
		}
	}
	if d.f == nil && !d.open(t, day, int64(len(p))) {
		return
	}
	n, _ := d.f.Write(p)
	d.size += int64(n)
}

func (d *dayFile) open(t time.Time, day string, need int64) bool {
	files := listFiles(d.dir, d.name)
	if d.day != day {
		d.day, d.part = day, 0
		for _, f := range files {
			if f.day == day && f.part > d.part {
				d.part = f.part
			}
		}
	}
	for {
		fi, err := os.Stat(d.path())
		if err != nil || fi.Size() == 0 || fi.Size()+need <= d.max {
			break
		}
		d.part++
	}
	d.clean(t, files)
	f, err := os.OpenFile(d.path(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return false
	}
	d.f, d.size = f, 0
	if fi, err := f.Stat(); err == nil {
		d.size = fi.Size()
	}
	return true
}

func (d *dayFile) path() string {
	if d.part == 0 {
		return filepath.Join(d.dir, d.name+"-"+d.day+".log")
	}
	return filepath.Join(d.dir, fmt.Sprintf("%s-%s.%d.log", d.name, d.day, d.part))
}

func (d *dayFile) clean(t time.Time, files []logFile) {
	cutoff := t.AddDate(0, 0, -keepDays).Format("2006-01-02")
	var kept []logFile
	var sum int64
	for _, f := range files {
		if f.path == d.path() {
			continue
		}
		if f.day < cutoff {
			_ = os.Remove(f.path)
			continue
		}
		kept = append(kept, f)
		sum += f.size
	}
	for i := 0; i < len(kept) && sum+d.max > d.total; i++ {
		if os.Remove(kept[i].path) == nil {
			sum -= kept[i].size
		}
	}
}

func (d *dayFile) close() {
	if d.f != nil {
		_ = d.f.Close()
		d.f = nil
	}
}

var fileName = regexp.MustCompile(`^(.+)-(\d{4}-\d{2}-\d{2})(?:\.(\d+))?\.log$`)

type logFile struct {
	path, name, day string
	part            int
	size            int64
}

// listFiles is the day files in dir, of name when it is set, oldest first.
func listFiles(dir, name string) []logFile {
	ents, _ := os.ReadDir(dir)
	var fs []logFile
	for _, e := range ents {
		m := fileName.FindStringSubmatch(e.Name())
		if m == nil || e.IsDir() || name != "" && m[1] != name {
			continue
		}
		f := logFile{path: filepath.Join(dir, e.Name()), name: m[1], day: m[2]}
		f.part, _ = strconv.Atoi(m[3])
		if fi, err := e.Info(); err == nil {
			f.size = fi.Size()
		}
		fs = append(fs, f)
	}
	sort.Slice(fs, func(i, j int) bool {
		if fs[i].day != fs[j].day {
			return fs[i].day < fs[j].day
		}
		return fs[i].part < fs[j].part
	})
	return fs
}

func safeName(name string) string {
	b := []byte(name)
	for i, c := range b {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
			b[i] = '_'
		}
	}
	if len(b) == 0 {
		return "atrium"
	}
	return string(b)
}

// AppendKept opens path for a process's stdout or stderr, appending after a start marker line, and first moves a
// file past 20 MB to path.1.
func AppendKept(path string) (*os.File, error) {
	if fi, err := os.Stat(path); err == nil && fi.Size() > keptMax {
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(f, "=== %s start pid=%d\n", time.Now().Format(stamp), os.Getpid())
	kept.Store(f, true)
	return f, nil
}

// Tail returns the last n lines of the day files in dir, oldest first, keeping only lines of component when it is set.
// With no day file yet it reads the atrium.log an older build rolled.
func Tail(dir, component string, n int) ([]string, error) {
	files := listFiles(dir, "")
	if len(files) == 0 {
		for _, p := range []string{"atrium.log.2", "atrium.log.1", "atrium.log"} {
			files = append(files, logFile{path: filepath.Join(dir, p)})
		}
	}
	var lines []string
	for i := len(files); i > 0; {
		j := i - 1
		for j > 0 && files[j-1].day == files[i-1].day {
			j--
		}
		for _, f := range files[j:i] {
			lines = append(lines, readLines(f.path, component)...)
		}
		if n > 0 && len(lines) >= n {
			break
		}
		i = j
	}
	byStamp(lines)
	if n > 0 && len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines, nil
}

func readLines(path, component string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	var out []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		if Match(sc.Text(), component) {
			out = append(out, sc.Text())
		}
	}
	return out
}

func byStamp(lines []string) {
	sort.SliceStable(lines, func(i, j int) bool {
		a, _, _ := strings.Cut(lines[i], " ")
		b, _, _ := strings.Cut(lines[j], " ")
		return a < b
	})
}

// Match reports whether a log line belongs to component: its "[component]" tag. An empty component matches all.
func Match(line, component string) bool {
	return component == "" || strings.Contains(line, "["+component+"]")
}

// Follow prints lines of component appended to the day files in dir from now on, until ctx ends, picking up a file
// that starts after it does.
func Follow(ctx context.Context, dir, component string, w io.Writer, every time.Duration) error {
	read := map[string]int64{}
	for _, f := range listFiles(dir, "") {
		read[f.path] = f.size
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(every):
		}
		var lines []string
		for _, f := range listFiles(dir, "") {
			from := read[f.path]
			if f.size <= from {
				continue
			}
			got, n := completeLines(f.path, from)
			read[f.path] = from + n
			for _, l := range got {
				if Match(l, component) {
					lines = append(lines, l)
				}
			}
		}
		byStamp(lines)
		for _, l := range lines {
			fmt.Fprintln(w, l)
		}
	}
}

// completeLines is the whole lines of path from offset from, and how many bytes they took.
func completeLines(path string, from int64) ([]string, int64) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0
	}
	defer func() { _ = f.Close() }()
	if _, err := f.Seek(from, io.SeekStart); err != nil {
		return nil, 0
	}
	var out []string
	var n int64
	br := bufio.NewReader(f)
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return out, n
		}
		n += int64(len(line))
		out = append(out, strings.TrimRight(line, "\r\n"))
	}
}

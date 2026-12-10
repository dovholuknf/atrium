//go:build integration

package api

import (
	"context"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/store"
)

func TestWithoutCleanupTags(t *testing.T) {
	t.Parallel()
	got := withoutCleanupTags([]string{"link:x", "cleanup:when-done", "cleanup:offered", "pr"})
	if !reflect.DeepEqual(got, []string{"link:x", "pr"}) {
		t.Fatalf("got %v", got)
	}
}

// Two boards both see a marked card reach done and both ask to offer the close. Exactly one is told yes.
func TestCleanupOfferIsClaimedByExactlyOneCaller(t *testing.T) {
	t.Parallel()
	oh, card, _, _ := openForClose(t)
	task, _ := oh.srv.st.Get(card)
	if err := oh.srv.st.SetTags(card, append(task.Tags, "cleanup:when-done")); err != nil {
		t.Fatal(err)
	}
	const boards = 8
	codes := make([]int, boards)
	var wg sync.WaitGroup
	for i := 0; i < boards; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			codes[i] = post(t, oh.h, "/v1/tasks/"+card+"/cleanup-offer", map[string]any{}).Code
		}(i)
	}
	wg.Wait()
	won, lost := 0, 0
	for _, c := range codes {
		switch c {
		case 200:
			won++
		case 409:
			lost++
		default:
			t.Fatalf("codes %v", codes)
		}
	}
	if won != 1 || lost != boards-1 {
		t.Fatalf("claims: %d won, %d lost: %v", won, lost, codes)
	}
	got, _ := oh.srv.st.Get(card)
	var offered, pending bool
	for _, g := range got.Tags {
		offered = offered || g == "cleanup:offered"
		pending = pending || g == "cleanup:when-done"
	}
	if !offered || pending {
		t.Fatalf("tags %v", got.Tags)
	}
}

// The operator's own close takes the marks off, so the card is never offered a close it already had.
func TestCloseTakesTheCleanupMarksOff(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: a real server with git worktrees and a database")
	}
	t.Parallel()
	oh, card, _, _ := openForClose(t)
	task, _ := oh.srv.st.Get(card)
	if err := oh.srv.st.SetTags(card, append(task.Tags, "cleanup:when-done")); err != nil {
		t.Fatal(err)
	}
	if code, out := closeCall(t, oh, card, map[string]any{"confirm": true}); code != 200 || !out.Closed {
		t.Fatalf("%d %+v", code, out)
	}
	got, _ := oh.srv.st.Get(card)
	for _, g := range got.Tags {
		if g == "cleanup:when-done" || g == "cleanup:offered" {
			t.Fatalf("tags %v", got.Tags)
		}
	}
}

// A trashed card keeps its folder, wears the trash tag, comes back paused, and the trash empties after TrashDays.
func TestTrashKeepsTheFolderAndRestores(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: a real server with git worktrees and a database")
	}
	t.Parallel()
	oh, card, wt, _ := openForClose(t)
	if code, out := closeCall(t, oh, card, map[string]any{"confirm": true, "trash": true}); code != 200 || !out.Closed {
		t.Fatalf("%d %+v", code, out)
	}
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("the trash removed the folder: %v", err)
	}
	got, _ := oh.srv.st.Get(card)
	if _, ok := trashedOn(got.Tags); !ok {
		t.Fatalf("tags %v", got.Tags)
	}
	rec := httptest.NewRecorder()
	oh.h.ServeHTTP(rec, httptest.NewRequest("GET", "/v1/trash", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"who":"user"`) || !strings.Contains(rec.Body.String(), card) {
		t.Fatalf("trash list %d %s", rec.Code, rec.Body.String())
	}
	if rec := post(t, oh.h, "/v1/tasks/"+card+"/restore", map[string]any{}); rec.Code != 200 {
		t.Fatalf("restore %d", rec.Code)
	}
	got, _ = oh.srv.st.Get(card)
	if _, ok := trashedOn(got.Tags); ok || got.Status != store.StatusPaused || slices.Contains(got.Tags, ClosedTag) {
		t.Fatalf("after restore: %v %v", got.Status, got.Tags)
	}
	if rec := post(t, oh.h, "/v1/tasks/"+card+"/close", map[string]any{"confirm": true, "trash": true}); rec.Code != 200 {
		t.Fatalf("trash again %d", rec.Code)
	}
	if rec := post(t, oh.h, "/v1/trash/"+card+"/delete", nil); rec.Code != 200 {
		t.Fatalf("delete now %d", rec.Code)
	}
	if _, err := os.Stat(wt); err == nil {
		t.Fatal("delete now did not free the folder")
	}
}

func TestTrashExpiryFreesTheFolder(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: a real server with git worktrees and a database")
	}
	t.Parallel()
	oh, card, wt, _ := openForClose(t)
	if code, out := closeCall(t, oh, card, map[string]any{"confirm": true, "trash": true}); code != 200 || !out.Closed {
		t.Fatalf("%d %+v", code, out)
	}
	got, _ := oh.srv.st.Get(card)
	old := TrashTagPrefix + time.Now().AddDate(0, 0, -TrashDays-1).Format("2006-01-02")
	_ = oh.srv.st.SetTags(card, append(withoutTrashTag(got.Tags), old))
	oh.srv.EmptyTrash(context.Background())
	if _, err := os.Stat(wt); err == nil {
		t.Fatal("the expired trash did not free the folder")
	}
}

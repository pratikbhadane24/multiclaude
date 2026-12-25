package chats

import (
	"os"
	"path/filepath"
	"testing"
)

const recallID = "0ad1b71e-d96f-4047-adc0-c0e926fce342"

func TestRecall_BringsAnArchivedChatBack(t *testing.T) {
	dir, archive := dirs(t)
	newChat(recallID, "A", "", t0).says("m1", "x").write(t, archive2(t, archive))

	back, err := Recall(dir, archive, recallID)

	if err != nil || !back {
		t.Fatalf("back=%v err=%v", back, err)
	}
	if _, err := os.Stat(filepath.Join(dir, recallID+jsonlExt)); err != nil {
		t.Fatal(err)
	}
}

func TestRecall_LeavesEverythingElseAlone(t *testing.T) {
	dir, archive := dirs(t)
	newChat(recallID, "A", "", t0).says("old", "x").write(t, archive2(t, archive))
	newChat(recallID, "A", "", t0).says("new", "x").write(t, dir)
	for _, id := range []string{recallID, "", "search words", "../" + recallID, "11111111-d96f-4047-adc0-c0e926fce342"} {
		if back, err := Recall(dir, archive, id); back || err != nil {
			t.Errorf("%q: back=%v err=%v", id, back, err)
		}
	}
}

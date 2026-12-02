package bot

import (
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	tele "gopkg.in/telebot.v3"
)

func TestParseMatchPagePayload(t *testing.T) {
	id := uuid.MustParse("11111111-1111-1111-1111-111111111111")

	gotID, page, fromSaved, err := parseMatchPagePayload(id.String())
	if err != nil || gotID != id || page != -1 || fromSaved {
		t.Fatalf("digest payload: id=%s page=%d saved=%v err=%v", gotID, page, fromSaved, err)
	}

	gotID, page, fromSaved, err = parseMatchPagePayload(id.String() + "|3")
	if err != nil || gotID != id || page != 3 || fromSaved {
		t.Fatalf("inbox payload: id=%s page=%d saved=%v err=%v", gotID, page, fromSaved, err)
	}

	gotID, page, fromSaved, err = parseMatchPagePayload(id.String() + "|0|s")
	if err != nil || gotID != id || page != 0 || !fromSaved {
		t.Fatalf("saved payload: id=%s page=%d saved=%v err=%v", gotID, page, fromSaved, err)
	}
}

func TestUnchangedMessage(t *testing.T) {
	if !unchangedMessage(tele.ErrSameMessageContent) || !unchangedMessage(tele.ErrMessageNotModified) {
		t.Fatal("expected telegram not-modified errors to be ignored")
	}
	if !unchangedMessage(fmt.Errorf("edit: %w", tele.ErrSameMessageContent)) {
		t.Fatal("wrapped not-modified should still match")
	}
	if unchangedMessage(errors.New("telegram: something else")) {
		t.Fatal("unrelated error should surface")
	}
}

func TestMatchButtonData(t *testing.T) {
	id := "11111111-1111-1111-1111-111111111111"
	if got := matchButtonData(id, -1, false); len(got) != 1 || got[0] != id {
		t.Fatalf("digest data: %#v", got)
	}
	got := matchButtonData(id, 2, true)
	if len(got) != 3 || got[0] != id || got[1] != "2" || got[2] != "s" {
		t.Fatalf("saved data: %#v", got)
	}
}

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

func bdWaitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not reached")
}

func TestBdFetchFailureIsVisibleAndNotAnEmptyBoard(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer bad.Close()
	a := &App{ctx: context.Background()}
	st := &bdState{host: herdr.LocalHostID, boardID: "b1", be: &herdr.Backend{HostID: herdr.LocalHostID, Base: bad.URL, HTTP: bad.Client()}}
	a.bd.cur = st
	a.bdFetchBoardOf(st)
	bdWaitFor(t, func() bool { return st.cardsErr != "" })
	if st.cardsFor == "b1" {
		t.Fatal("failed fetch must not mark board as loaded (would render an empty board)")
	}
	if !strings.Contains(st.cardsErr, "500") {
		t.Fatalf("cardsErr missing status: %q", st.cardsErr)
	}
	// Next successful fetch clears the error and loads the cards.
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"board":{"id":"b1","name":"承诺 OS 跟进"},"cards":[{"id":"c1","boardId":"b1","title":"card","column":"todo","order":0}]}`))
	}))
	defer good.Close()
	st.be = &herdr.Backend{HostID: herdr.LocalHostID, Base: good.URL, HTTP: good.Client()}
	a.bdFetchBoardOf(st)
	bdWaitFor(t, func() bool { return st.cardsFor == "b1" })
	if st.cardsErr != "" || len(st.cards) != 1 || st.cards[0].Column != "todo" {
		t.Fatalf("successful fetch did not clear error/load cards: err=%q cards=%#v", st.cardsErr, st.cards)
	}
}

func TestBdPickBoardWithSavedPrefLoadsItsCards(t *testing.T) {
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"board":{"id":"b1","name":"承诺 OS 跟进"},"cards":[{"id":"c1","boardId":"b1","title":"card","column":"todo","order":0}]}`))
	}))
	defer good.Close()
	a := &App{ctx: context.Background()}
	st := &bdState{host: herdr.LocalHostID, boards: []bdBoard{{ID: "b1", Name: "承诺 OS 跟进"}},
		boardID: "b1", prefRead: true, be: &herdr.Backend{HostID: herdr.LocalHostID, Base: good.URL, HTTP: good.Client()}}
	a.bd.cur = st
	a.bdPickBoardOf(st)
	bdWaitFor(t, func() bool { return st.cardsFor == "b1" })
	if len(st.cards) != 1 {
		t.Fatalf("saved board pref must load cards, got %#v", st.cards)
	}
}

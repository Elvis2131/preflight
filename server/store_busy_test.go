package server

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"preflight/core"
)

// SQLite lets one writer in at a time. The others wait for their turn: nobody is told that the database is locked.
// Two stores on one file stand for two processes.
func TestStore_ManyWritersAtOnceWaitForEachOther(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.db")
	var stores []*Store
	for range 2 {
		s, err := OpenStore(path)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		stores = append(stores, s)
	}
	const writers, versions = 24, 12
	problems := make(chan error, writers*versions)
	var wg sync.WaitGroup
	for w := range writers {
		wg.Go(func() {
			s, sid := stores[w%2], fmt.Sprintf("s%d", w)
			if err := s.EnsureSession(sid); err != nil {
				problems <- err
				return
			}
			for n := 1; n <= versions; n++ {
				if err := s.StoreVersion(StoredVersion{SessionID: sid, VersionNumber: n, IR: &core.IR{VersionHash: strings.Repeat("x", 20000)}}); err != nil {
					problems <- err
				}
				if _, ok, err := stores[(w+1)%2].GetVersion(sid, n); err != nil || !ok {
					problems <- fmt.Errorf("%s version %d, read by the other store: %v %v", sid, n, ok, err)
				}
			}
		})
	}
	wg.Wait()
	close(problems)
	for err := range problems {
		t.Error(err)
	}
}

// A problem with the database is the server's, not the caller's, and its words are not the caller's to read.
func TestWriteError_StorageProblem(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.db")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, broken := store.db.Exec(`INSERT INTO nowhere VALUES (1)`)

	// Somebody else holds the write lock, and this connection was told not to wait.
	holder, err := sql.Open("sqlite", path+"?_txlock=immediate")
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	tx, err := holder.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	impatient, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer impatient.Close()
	_, busy := impatient.Exec(`INSERT INTO sessions (id) VALUES ('x')`)

	for _, c := range []struct {
		name string
		err  error
		code int
		word string
	}{
		{"broken", broken, http.StatusInternalServerError, "storage_failed"},
		{"busy", busy, http.StatusServiceUnavailable, "storage_busy"},
	} {
		if c.err == nil {
			t.Fatalf("%s: the setup made no error", c.name)
		}
		rec := httptest.NewRecorder()
		writeError(rec, fmt.Errorf("server: store version 2 for session a: %w", c.err))
		var body errorBody
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != c.code || body.Code != c.word {
			t.Errorf("%s: got %d %s, want %d %s", c.name, rec.Code, rec.Body, c.code, c.word)
		}
		if strings.Contains(body.Message, "SQLITE") || strings.Contains(body.Message, "nowhere") {
			t.Errorf("%s: the message shows the database's own words: %s", c.name, body.Message)
		}
	}
}

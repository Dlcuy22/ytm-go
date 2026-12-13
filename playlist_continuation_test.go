package ytm

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

// TestGetPlaylistContinuationAuthAndShelfShape pins two continuation fixes:
// the paging request carries account credentials when the client is signed
// in, and a musicShelfContinuation response parses like the playlist shelf.
func TestGetPlaylistContinuationAuthAndShelfShape(t *testing.T) {
	var cookie, authHeader string
	client, server := authedClient(t, func(w http.ResponseWriter, r *http.Request) {
		cookie = r.Header.Get("Cookie")
		authHeader = r.Header.Get("Authorization")
		io.WriteString(w, `{"continuationContents":{"musicShelfContinuation":{"contents":[],"continuations":[{"nextContinuationData":{"continuation":"tok3"}}]}}}`)
	})
	defer server.Close()

	_, cont, err := client.GetPlaylistContinuation(context.Background(), false, "tok2", 0)
	if err != nil {
		t.Fatalf("GetPlaylistContinuation: %v", err)
	}
	if !strings.Contains(cookie, "SAPISID=") {
		t.Errorf("continuation missing account cookie: %q", cookie)
	}
	if !strings.HasPrefix(authHeader, "SAPISIDHASH ") {
		t.Errorf("continuation missing authorization header: %q", authHeader)
	}
	if cont == nil || cont.Token != "tok3" {
		t.Fatalf("continuation: got %+v, want tok3", cont)
	}
}

// TestGetPlaylistContinuationAnonymousWithoutAuth keeps the public path: a
// client with no credentials sends no account headers.
func TestGetPlaylistContinuationAnonymousWithoutAuth(t *testing.T) {
	var cookie string
	client, server := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		cookie = r.Header.Get("Cookie")
		io.WriteString(w, `{"continuationContents":{"musicPlaylistShelfContinuation":{"contents":[],"continuations":[{"nextContinuationData":{"continuation":"tok3"}}]}}}`)
	})
	defer server.Close()

	_, cont, err := client.GetPlaylistContinuation(context.Background(), false, "tok2", 0)
	if err != nil {
		t.Fatalf("GetPlaylistContinuation: %v", err)
	}
	if cookie != "" {
		t.Errorf("anonymous continuation sent a cookie: %q", cookie)
	}
	if cont == nil || cont.Token != "tok3" {
		t.Fatalf("continuation: got %+v, want tok3", cont)
	}
}

// TestLoadPlaylistContinuationFromMusicShelf checks the first page surfaces
// its paging token when the shelf arrives as a plain music shelf, as
// account playlists such as Liked Music do.
func TestLoadPlaylistContinuationFromMusicShelf(t *testing.T) {
	client, server := authedClient(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"contents":{"singleColumnBrowseResultsRenderer":{"tabs":[{"tabRenderer":{"content":{"sectionListRenderer":{"contents":[{"musicShelfRenderer":{"contents":[],"continuations":[{"nextContinuationData":{"continuation":"tok2"}}]}}]}}}}]}}}`)
	})
	defer server.Close()

	pl, err := client.LoadPlaylist(context.Background(), "LM", nil, nil, nil, false)
	if err != nil {
		t.Fatalf("LoadPlaylist: %v", err)
	}
	if pl == nil || pl.Continuation == nil || pl.Continuation.Token != "tok2" {
		t.Fatalf("continuation: got %+v, want tok2", pl.Continuation)
	}
}

// TestGetPlaylistContinuationTokenFromItem checks the shelf branch falls
// back to a continuation item token when the shelf carries no continuations
// list, the shape later Liked Music pages arrive in.
func TestGetPlaylistContinuationTokenFromItem(t *testing.T) {
	client, server := authedClient(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"continuationContents":{"musicShelfContinuation":{"contents":[{"continuationItemRenderer":{"continuationEndpoint":{"continuationCommand":{"token":"tok-item"}}}}]}}}`)
	})
	defer server.Close()

	_, cont, err := client.GetPlaylistContinuation(context.Background(), false, "tok2", 0)
	if err != nil {
		t.Fatalf("GetPlaylistContinuation: %v", err)
	}
	if cont == nil || cont.Token != "tok-item" {
		t.Fatalf("continuation: got %+v, want tok-item", cont)
	}
}

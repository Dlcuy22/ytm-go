// Package ytm provides models and definitions for YouTube Music InnerTube requests and responses.
//
// Purpose:
//
//	Verify the history surface: dated shelf parsing, removal token
//	extraction, continuation following, and the incomplete signal.
//
// Key Components:
//   - TestGetHistoryRequiresAuth
//   - TestGetHistoryParsesShelvesAndFollowsContinuations
//   - TestGetHistoryIncompleteWhenContinuationFails
//
// Dependencies:
//   - encoding/json
//   - errors
//   - net/http
//   - testing
//
// Error Types:
//   - None
package ytm

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"
)

func historyItem(videoID, title, artist, removalToken string) map[string]any {
	item := map[string]any{
		"musicResponsiveListItemRenderer": map[string]any{
			"playlistItemData": map[string]any{"videoId": videoID},
			"thumbnail": map[string]any{
				"musicThumbnailRenderer": map[string]any{
					"thumbnail": map[string]any{
						"thumbnails": []map[string]any{{"url": "https://i.ytimg.com/vi/" + videoID + "/hqdefault.jpg"}},
					},
				},
			},
			"flexColumns": []map[string]any{
				{"musicResponsiveListItemFlexColumnRenderer": map[string]any{
					"text": map[string]any{"runs": []map[string]any{{"text": title}}},
				}},
				{"musicResponsiveListItemFlexColumnRenderer": map[string]any{
					"text": map[string]any{"runs": []map[string]any{
						{"text": artist, "navigationEndpoint": map[string]any{
							"browseEndpoint": map[string]any{"browseId": "UC1234567890"},
						}},
					}},
				}},
			},
			"fixedColumns": []map[string]any{
				{"musicResponsiveListItemFixedColumnRenderer": map[string]any{
					"text": map[string]any{"runs": []map[string]any{{"text": "3:45"}}},
				}},
			},
		},
	}
	renderer := item["musicResponsiveListItemRenderer"].(map[string]any)
	if removalToken != "" {
		renderer["menu"] = map[string]any{
			"menuRenderer": map[string]any{
				"items": []map[string]any{
					{"menuServiceItemRenderer": map[string]any{
						"icon":            map[string]any{"iconType": "ADD_TO_QUEUE"},
						"serviceEndpoint": map[string]any{"feedbackEndpoint": map[string]any{"feedbackToken": "queue-token"}},
					}},
					{"menuServiceItemRenderer": map[string]any{
						"icon":            map[string]any{"iconType": "REMOVE_FROM_HISTORY"},
						"serviceEndpoint": map[string]any{"feedbackEndpoint": map[string]any{"feedbackToken": removalToken}},
					}},
				},
			},
		}
	}
	return item
}

func historyShelf(title string, items []map[string]any, continuation string) map[string]any {
	shelf := map[string]any{
		"title":    map[string]any{"runs": []map[string]any{{"text": title}}},
		"contents": items,
	}
	if continuation != "" {
		shelf["continuations"] = []map[string]any{
			{"nextContinuationData": map[string]any{"continuation": continuation}},
		}
	}
	return map[string]any{"musicShelfRenderer": shelf}
}

// historyFirstPage is the FEmusic_history browse response: a "Today" shelf
// and a "This week" shelf whose continuation carries the next page.
func historyFirstPage(t *testing.T) string {
	t.Helper()
	body := map[string]any{
		"contents": map[string]any{
			"singleColumnBrowseResultsRenderer": map[string]any{
				"tabs": []map[string]any{
					{"tabRenderer": map[string]any{
						"content": map[string]any{
							"sectionListRenderer": map[string]any{
								"contents": []map[string]any{
									historyShelf("Today", []map[string]any{
										historyItem("vid1", "One", "Artist A", "tok1"),
										historyItem("vid2", "Two", "Artist B", ""),
									}, ""),
									historyShelf("This week", []map[string]any{
										historyItem("vid3", "Three", "Artist C", "tok3"),
									}, "PAGE2"),
								},
							},
						},
					}},
				},
			},
		},
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal first page: %v", err)
	}
	return string(raw)
}

// historySecondPage answers a continuation request: a shelf continuation
// without its own title (it inherits the branch label) plus one appended
// bare item.
func historySecondPage(t *testing.T) string {
	t.Helper()
	body := map[string]any{
		"continuationContents": map[string]any{
			"musicShelfContinuation": map[string]any{
				"contents": []map[string]any{
					historyItem("vid4", "Four", "Artist D", ""),
				},
			},
		},
		"onResponseReceivedActions": []map[string]any{
			{"appendContinuationItemsAction": map[string]any{
				"continuationItems": []map[string]any{
					historyItem("vid5", "Five", "Artist E", "tok5"),
				},
			}},
		},
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal second page: %v", err)
	}
	return string(raw)
}

func TestGetHistoryRequiresAuth(t *testing.T) {
	client, server := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("handler called without credentials")
	})
	defer server.Close()

	if _, _, err := client.GetHistory(t.Context()); !errors.Is(err, ErrLoginRequired) {
		t.Fatalf("GetHistory error = %v, want ErrLoginRequired", err)
	}
}

func TestGetHistoryParsesShelvesAndFollowsContinuations(t *testing.T) {
	var browseID string
	client, server := authedClient(t, func(w http.ResponseWriter, r *http.Request) {
		body := decodeBody(t, r)
		w.Header().Set("Content-Type", "application/json")
		switch body["ctoken"] {
		case nil:
			browseID, _ = body["browseId"].(string)
			_, _ = w.Write([]byte(historyFirstPage(t)))
		case "PAGE2":
			_, _ = w.Write([]byte(historySecondPage(t)))
		default:
			t.Errorf("unexpected ctoken %v", body["ctoken"])
			w.WriteHeader(http.StatusNotFound)
		}
	})
	defer server.Close()

	entries, complete, err := client.GetHistory(t.Context())
	if err != nil {
		t.Fatalf("GetHistory: %v", err)
	}
	if !complete {
		t.Fatal("GetHistory complete = false, want true")
	}
	if browseID != "FEmusic_history" {
		t.Fatalf("browseId = %q, want FEmusic_history", browseID)
	}

	want := []struct {
		id, label, token string
	}{
		{"vid1", "Today", "tok1"},
		{"vid2", "Today", ""},
		{"vid3", "This week", "tok3"},
		{"vid4", "This week", ""},
		{"vid5", "This week", "tok5"},
	}
	if len(entries) != len(want) {
		t.Fatalf("entries = %d, want %d: %+v", len(entries), len(want), entries)
	}
	for i, w := range want {
		got := entries[i]
		if got.Song.ID != w.id || got.PlayedText != w.label || got.FeedbackToken != w.token {
			t.Errorf("entry %d = (%q, %q, %q), want (%q, %q, %q)", i, got.Song.ID, got.PlayedText, got.FeedbackToken, w.id, w.label, w.token)
		}
	}
	if entries[0].Song.DurationMs != 225_000 {
		t.Errorf("vid1 duration = %d, want 225000", entries[0].Song.DurationMs)
	}
	if len(entries[0].Song.Artists) != 1 || entries[0].Song.Artists[0].Name != "Artist A" {
		t.Errorf("vid1 artists = %+v, want Artist A", entries[0].Song.Artists)
	}
}

func TestGetHistoryIncompleteWhenContinuationFails(t *testing.T) {
	client, server := authedClient(t, func(w http.ResponseWriter, r *http.Request) {
		body := decodeBody(t, r)
		if body["ctoken"] == "PAGE2" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(historyFirstPage(t)))
	})
	defer server.Close()

	entries, complete, err := client.GetHistory(t.Context())
	if err == nil {
		t.Fatal("GetHistory error = nil, want the continuation failure")
	}
	if complete {
		t.Fatal("GetHistory complete = true, want false")
	}
	if entries != nil {
		t.Fatalf("entries = %v, want nil on failure", entries)
	}
}

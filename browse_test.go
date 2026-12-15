package ytm

import (
	"encoding/json"
	"testing"
)

func TestProcessRowsKeepsHeaderlessShelfWithMetadata(t *testing.T) {
	raw := []byte(`[
		{
			"musicCarouselShelfRenderer": {
				"shelfId": "shelf-speed",
				"numItemsPerColumn": "2",
				"contents": [
					{"musicResponsiveListItemRenderer": {"playlistItemData": {"videoId": "abc123"}, "thumbnail": {"musicThumbnailRenderer": {"thumbnail": {"thumbnails": [{"url": "https://i.ytimg.com/vi/abc123/hqdefault.jpg", "width": 60, "height": 60}]}}}}},
					{"musicResponsiveListItemRenderer": {"playlistItemData": {"videoId": "def456"}, "thumbnail": {"musicThumbnailRenderer": {"thumbnail": {"thumbnails": [{"url": "https://i.ytimg.com/vi/def456/hqdefault.jpg", "width": 60, "height": 60}]}}}}}
				]
			}
		},
		{
			"musicCarouselShelfRenderer": {
				"shelfId": "shelf-mix",
				"numItemsPerColumn": "4",
				"header": {"musicCarouselShelfBasicHeaderRenderer": {"title": {"runs": [{"text": "Song mixes"}]}}},
				"contents": [
					{"musicResponsiveListItemRenderer": {"playlistItemData": {"videoId": "xyz789"}, "thumbnail": {"musicThumbnailRenderer": {"thumbnail": {"thumbnails": [{"url": "https://i.ytimg.com/vi/xyz789/hqdefault.jpg", "width": 60, "height": 60}]}}}}}
				]
			}
		}
	]`)

	var shelves []YoutubeiShelf
	if err := json.Unmarshal(raw, &shelves); err != nil {
		t.Fatalf("unmarshal shelves: %v", err)
	}

	layouts := (&Client{}).processRows(shelves, "en")
	if len(layouts) != 2 {
		t.Fatalf("layouts = %d, want 2 (headerless shelf must survive)", len(layouts))
	}

	headerless := layouts[0]
	if headerless.HasHeader {
		t.Fatalf("headerless layout HasHeader = true, want false")
	}
	if headerless.Title != "" {
		t.Fatalf("headerless layout Title = %q, want empty", headerless.Title)
	}
	if headerless.ShelfID != "shelf-speed" {
		t.Fatalf("headerless layout ShelfID = %q, want shelf-speed", headerless.ShelfID)
	}
	if headerless.NumItemsPerColumn != 2 {
		t.Fatalf("headerless layout NumItemsPerColumn = %d, want 2", headerless.NumItemsPerColumn)
	}
	if headerless.Type != LayoutTypeGridAlt {
		t.Fatalf("headerless layout Type = %q, want GRID_ALT", headerless.Type)
	}
	if len(headerless.Items) != 2 {
		t.Fatalf("headerless layout Items = %d, want 2", len(headerless.Items))
	}

	titled := layouts[1]
	if !titled.HasHeader || titled.Title != "Song mixes" {
		t.Fatalf("titled layout = %+v, want HasHeader with title Song mixes", titled)
	}
	if titled.ShelfID != "shelf-mix" || titled.NumItemsPerColumn != 4 {
		t.Fatalf("titled layout ShelfID=%q NumItemsPerColumn=%d, want shelf-mix/4", titled.ShelfID, titled.NumItemsPerColumn)
	}
	if len(titled.Items) != 1 {
		t.Fatalf("titled layout Items = %d, want 1", len(titled.Items))
	}
}

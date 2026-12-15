package ytm

import (
	"encoding/json"
	"testing"
)

func TestProcessRowsGridCarouselShelfLockupItems(t *testing.T) {
	raw := []byte(`[
		{
			"musicGridCarouselShelfViewModel": {
				"header": {"sectionHeaderViewModel": {"headline": {"content": "Speed dial"}}},
				"contents": [
					{
						"lockupViewModel": {
							"contentType": "LOCKUP_CONTENT_TYPE_SPEED_DIAL",
							"metadata": {"lockupMetadataViewModel": {"title": {"content": "Song One"}}},
							"contentImage": {"thumbnailViewModel": {"image": {"sources": [{"url": "https://i.ytimg.com/vi/abc123/hqdefault.jpg", "width": 60, "height": 60}]}}},
							"rendererContext": {"commandContext": {"onTap": {"innertubeCommand": {"watchEndpoint": {"videoId": "abc123", "playlistId": "RDAMVMabc123", "params": "wAEB"}}}}}
						}
					},
					{
						"lockupViewModel": {
							"contentType": "LOCKUP_CONTENT_TYPE_SPEED_DIAL",
							"metadata": {"lockupMetadataViewModel": {"title": {"content": "Album One"}}},
							"contentImage": {"thumbnailViewModel": {"image": {"sources": [{"url": "https://i.ytimg.com/vi/def456/hqdefault.jpg", "width": 60, "height": 60}]}}},
							"rendererContext": {"commandContext": {"onTap": {"innertubeCommand": {"watchPlaylistEndpoint": {"playlistId": "MPREALBUM1", "params": "wAEB"}}}}}
						}
					}
				]
			}
		}
	]`)

	var shelves []YoutubeiShelf
	if err := json.Unmarshal(raw, &shelves); err != nil {
		t.Fatalf("unmarshal shelves: %v", err)
	}

	layouts := (&Client{}).processRows(shelves, "en")
	if len(layouts) != 1 {
		t.Fatalf("layouts = %d, want 1 grid carousel shelf", len(layouts))
	}
	layout := layouts[0]
	if layout.Type != LayoutTypeGridCarousel {
		t.Fatalf("layout Type = %q, want GRID_CAROUSEL", layout.Type)
	}
	if !layout.HasHeader || layout.Title != "Speed dial" {
		t.Fatalf("layout = %+v, want titled Speed dial", layout)
	}
	if len(layout.Items) != 2 {
		t.Fatalf("layout Items = %d, want 2", len(layout.Items))
	}

	song, ok := layout.Items[0].(*Song)
	if !ok {
		t.Fatalf("item 0 = %T, want *Song", layout.Items[0])
	}
	if song.ID != "abc123" || song.Name != "Song One" || song.Type != SongTypeSong {
		t.Fatalf("song = %+v, want abc123/Song One/SONG", song)
	}
	if song.Thumbnail == nil || song.Thumbnail.UrlA == "" {
		t.Fatalf("song Thumbnail = %+v, want provider with URL", song.Thumbnail)
	}

	album, ok := layout.Items[1].(*Playlist)
	if !ok {
		t.Fatalf("item 1 = %T, want *Playlist", layout.Items[1])
	}
	if album.ID != "MPREALBUM1" || album.Name != "Album One" || album.Type != PlaylistTypeAlbum {
		t.Fatalf("album = %+v, want MPREALBUM1/Album One/ALBUM", album)
	}
}
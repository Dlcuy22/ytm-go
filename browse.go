// Package ytm provides models and definitions for YouTube Music InnerTube requests and responses.
//
// Purpose:
//   Implement song feed browse views and view more pagination.
//
// Key Components:
//   - GetSongFeed: requests and pages the home music feed using browse endpoint
//   - GetGenericFeedViewMore: loads a specific view-more section (like listen again)
//   - processRows: maps unmarshaled browse shelf rows into display layouts
//
// Dependencies:
//   - context
//   - strings
//
// Error Types:
//   - None
//
package ytm

import (
	"context"
	"strings"
)

/*
GetSongFeed retrieves the structured feed layouts for home browse view.

    params:
          ctx: execution context
          minRows: minimum rows to load before stopping pagination
          params: optional InnerTube chip search params
          continuation: optional pagination ctoken
    returns:
          *FeedLoadResult: list of loaded layouts and continuation metadata
          error: network or parsing error
*/
func (c *Client) GetSongFeed(ctx context.Context, minRows int, params *string, continuation *string) (*FeedLoadResult, error) {
	return c.getSongFeed(ctx, "FEmusic_home", minRows, params, continuation, c.auth != nil)
}

/*
GetSongFeedWithBrowse retrieves a named browse feed, optionally as the signed-in
account.

The browse targets that matter for a music client are FEmusic_home (the home
feed), FEmusic_explore, FEmusic_charts, FEmusic_new_releases_albums and
FEmusic_moods_and_genres. Sending browseId is what makes the response a real
home feed: without it the endpoint still answers, but with a generic anonymous
selection rather than the account's own rows.

authed controls whether the account cookie is sent. For FEmusic_home the
difference is measurable: a signed-in request returns more rows and carousels
than an anonymous one. Callers without credentials should pass false.

    params:
          ctx: execution context
          browseID: browse target, e.g. "FEmusic_home"
          minRows: minimum rows to load before stopping pagination
          params: optional InnerTube chip search params
          continuation: optional pagination ctoken
          authed: send the account cookie
    returns:
          *FeedLoadResult: list of loaded layouts and continuation metadata
          error: network or parsing error
*/
func (c *Client) GetSongFeedWithBrowse(ctx context.Context, browseID string, minRows int, params *string, continuation *string, authed bool) (*FeedLoadResult, error) {
	return c.getSongFeed(ctx, browseID, minRows, params, continuation, authed)
}

func (c *Client) getSongFeed(ctx context.Context, browseID string, minRows int, params *string, continuation *string, authed bool) (*FeedLoadResult, error) {
	hl := c.hl

	performRequest := func(ctoken string) (*YoutubeiBrowseResponse, error) {
		bodyParams := map[string]any{}
		if browseID != "" {
			bodyParams["browseId"] = browseID
		}
		if params != nil {
			bodyParams["params"] = *params
		}

		path := "browse"
		if ctoken != "" {
			path = "browse?ctoken=" + ctoken + "&continuation=" + ctoken + "&type=next"
		}

		var resp YoutubeiBrowseResponse
		err := c.doInnerTube(ctx, path, GetContextWebRemix(c.hl), bodyParams, authed, &resp)
		if err != nil {
			return nil, err
		}
		return &resp, nil
	}

	var ctoken string
	if continuation != nil {
		ctoken = *continuation
	}

	data, err := performRequest(ctoken)
	if err != nil {
		return nil, err
	}

	filterChips := data.GetHeaderChips()

	var layouts []MediaItemLayout
	shelves := data.GetShelves(ctoken != "")
	layouts = append(layouts, c.processRows(shelves, hl)...)

	nextCtoken := data.CToken()
	for nextCtoken != "" && minRows >= 1 && len(layouts) < minRows {
		data, err = performRequest(nextCtoken)
		if err != nil {
			break
		}
		nextCtoken = data.CToken()
		shelves = data.GetShelves(true)
		if len(shelves) == 0 {
			break
		}
		layouts = append(layouts, c.processRows(shelves, hl)...)
	}

	return &FeedLoadResult{
		Layouts:      layouts,
		Continuation: nextCtoken,
		FilterChips:  filterChips,
	}, nil
}

/*
GetGenericFeedViewMore loads items for a dedicated section browse ID.

    params:
          ctx: execution context
          browseID: browse target ID
    returns:
          []MediaItem: list of loaded media items
          error: network or parsing error
*/
func (c *Client) GetGenericFeedViewMore(ctx context.Context, browseID string) ([]MediaItem, error) {
	var resp YoutubeiBrowseResponse
	err := c.doInnerTube(ctx, "browse", GetContextWebRemix(c.hl), map[string]any{
		"browseId": browseID,
	}, true, &resp)
	if err != nil {
		return nil, err
	}

	defer func() {
		if r := recover(); r != nil {
			c.logPanic("GetGenericFeedViewMore", r)
		}
	}()
	shelves := resp.GetShelves(false)
	if len(shelves) > 0 {
		return shelves[0].GetMediaItems(c.hl), nil
	}
	return nil, nil
}

func (c *Client) processRows(shelves []YoutubeiShelf, hl string) []MediaItemLayout {
	var layouts []MediaItemLayout
	for _, shelf := range shelves {
		renderer := shelf.GetRenderer()
		if renderer == nil {
			continue
		}

		var header *HeaderRenderer
		if shelf.MusicGridCarouselShelfViewModel != nil && shelf.MusicGridCarouselShelfViewModel.Header != nil && shelf.MusicGridCarouselShelfViewModel.Header.SectionHeaderViewModel != nil && shelf.MusicGridCarouselShelfViewModel.Header.SectionHeaderViewModel.Headline != nil && shelf.MusicGridCarouselShelfViewModel.Header.SectionHeaderViewModel.Headline.Content != "" {
			header = &HeaderRenderer{Title: &TextRuns{Runs: []TextRun{{Text: shelf.MusicGridCarouselShelfViewModel.Header.SectionHeaderViewModel.Headline.Content}}}}
		} else if shelf.MusicCarouselShelfRenderer != nil && shelf.MusicCarouselShelfRenderer.Header != nil {
			header = shelf.MusicCarouselShelfRenderer.Header.GetRenderer()
		} else if shelf.MusicShelfRenderer != nil {
			header = &HeaderRenderer{Title: shelf.MusicShelfRenderer.Title}
		} else if shelf.MusicPlaylistShelfRenderer != nil {
			header = &HeaderRenderer{Title: shelf.MusicPlaylistShelfRenderer.Title}
		} else if shelf.MusicCardShelfRenderer != nil {
			if shelf.MusicCardShelfRenderer.Header.MusicCardShelfHeaderBasicRenderer != nil {
				header = &HeaderRenderer{Title: shelf.MusicCardShelfRenderer.Header.MusicCardShelfHeaderBasicRenderer.Title}
			}
		}

		// Headerless shelves (e.g. Speed dial) are kept with an empty title
		// and HasHeader=false; callers identify them structurally.
		hasHeader := header != nil && header.Title != nil
		titleText := ""
		subtitleText := ""
		if hasHeader {
			titleText = header.Title.FirstText()
			if header.Subtitle != nil {
				subtitleText = header.Subtitle.FirstText()
			} else if header.Strapline != nil {
				subtitleText = header.Strapline.FirstText()
			}
		}

		items := shelf.GetMediaItems(hl)

		var viewMore *PageRef
		if shelf.GetNavigationEndpoint() != nil && shelf.GetNavigationEndpoint().BrowseEndpoint != nil {
			be := shelf.GetNavigationEndpoint().BrowseEndpoint
			viewMore = &PageRef{
				BrowseID:     be.BrowseID,
				BrowseParams: be.Params,
			}
		}

		if hasHeader && len(header.Title.Runs) > 0 && header.Title.Runs[0].NavigationEndpoint != nil && header.Title.Runs[0].NavigationEndpoint.BrowseEndpoint != nil {
			be := header.Title.Runs[0].NavigationEndpoint.BrowseEndpoint
			if strings.HasPrefix(be.BrowseID, "FEmusic_") {
				viewMore = &PageRef{
					BrowseID: be.BrowseID,
				}
			}
		}

		layoutType := LayoutTypeRow
		if shelf.MusicGridCarouselShelfViewModel != nil {
			layoutType = LayoutTypeGridCarousel
		}
		numItemsPerColumn := 0
		shelfID := ""
		if shelf.MusicCarouselShelfRenderer != nil {
			shelfID = shelf.MusicCarouselShelfRenderer.ShelfID
			if shelf.MusicCarouselShelfRenderer.NumItemsPerColumn != nil {
				numItemsPerColumn = int(*shelf.MusicCarouselShelfRenderer.NumItemsPerColumn)
				if numItemsPerColumn > 1 {
					layoutType = LayoutTypeGridAlt
				}
			}
		} else if shelf.MusicShelfRenderer != nil {
			shelfID = shelf.MusicShelfRenderer.ShelfID
		} else if shelf.MusicPlaylistShelfRenderer != nil {
			shelfID = shelf.MusicPlaylistShelfRenderer.ShelfID
		}

		browseID := ""
		if viewMore != nil {
			browseID = viewMore.BrowseID
		}

		layouts = append(layouts, MediaItemLayout{
			Items:             items,
			Title:             titleText,
			Subtitle:          subtitleText,
			ViewMore:          viewMore,
			Type:              layoutType,
			NumItemsPerColumn: numItemsPerColumn,
			ShelfID:           shelfID,
			BrowseID:          browseID,
			HasHeader:         hasHeader,
		})
	}
	return layouts
}

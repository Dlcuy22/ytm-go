// Package ytm provides models and definitions for YouTube Music InnerTube requests and responses.
//
// Purpose:
//
//	Read the account listening history: the dated shelves behind
//	FEmusic_history, following every continuation page to the end.
//
// Key Components:
//   - GetHistory: all history entries, newest first, with a complete flag
//   - HistoryEntry: one played song with its shelf label and removal token
//
// Dependencies:
//   - context
//
// Error Types:
//   - ErrLoginRequired: returned when the action is attempted without credentials
//   - ErrSessionExpired: returned when the server answers signed out
package ytm

import (
	"context"
)

// historyBrowseID is the browse target for the account listening history. The
// page is a section list of dated shelves ("Today", "This week", and so on);
// the shelf title is the only play-time information the response carries.
const historyBrowseID = "FEmusic_history"

// maxHistoryPages bounds continuation following, so a looping token cannot
// turn one history read into an endless fetch.
const maxHistoryPages = 200

// HistoryEntry is one played song from the account history. PlayedText is the
// shelf title the song sat under. FeedbackToken, when present, removes this
// entry from the account history through SendFeedback.
type HistoryEntry struct {
	Song          Song
	PlayedText    string
	FeedbackToken string
}

type historyBranch struct {
	token string
	label string
}

/*
GetHistory retrieves the account listening history, newest first.

Every continuation page is followed, so the result is the whole history the
endpoint will serve. complete reports whether that walk reached the end: it
is false when the page cap stopped it, and callers must not treat an
incomplete result as the full history (for example to delete local entries
the upstream no longer lists).

	params:
	      ctx: execution context
	returns:
	      []HistoryEntry: played songs in server order
	      bool: true when every page was fetched
	      error: ErrLoginRequired, ErrSessionExpired, or a network error
*/
func (c *Client) GetHistory(ctx context.Context) ([]HistoryEntry, bool, error) {
	if err := requireAuth(c.auth); err != nil {
		return nil, false, err
	}

	var first YoutubeiBrowseResponse
	err := c.doInnerTube(ctx, "browse", GetContextWebRemix(c.hl), map[string]any{
		"browseId": historyBrowseID,
	}, true, &first)
	if err != nil {
		return nil, false, err
	}
	if !first.SignedIn() {
		return nil, false, ErrSessionExpired
	}

	entries, branches := c.parseHistoryResponse(&first, "")
	seen := make(map[string]bool)
	pages := 0
	for len(branches) > 0 {
		branch := branches[0]
		branches = branches[1:]
		if branch.token == "" || seen[branch.token] {
			continue
		}
		seen[branch.token] = true
		if pages >= maxHistoryPages {
			return entries, false, nil
		}
		pages++

		var resp YoutubeiBrowseResponse
		err := c.doInnerTube(ctx, "browse", GetContextWebRemix(c.hl), map[string]any{
			"browseId":     historyBrowseID,
			"ctoken":       branch.token,
			"continuation": branch.token,
		}, true, &resp)
		if err != nil {
			return nil, false, err
		}
		if !resp.SignedIn() {
			return nil, false, ErrSessionExpired
		}
		pageEntries, pageBranches := c.parseHistoryResponse(&resp, branch.label)
		entries = append(entries, pageEntries...)
		branches = append(branches, pageBranches...)
	}
	return entries, true, nil
}

// parseHistoryResponse reads one history page: the dated shelves of the first
// tab, any continuation shelves, and appended continuation items. It returns
// the entries found and every continuation branch the page offers.
func (c *Client) parseHistoryResponse(resp *YoutubeiBrowseResponse, inheritedLabel string) ([]HistoryEntry, []historyBranch) {
	var entries []HistoryEntry
	var branches []historyBranch

	var addShelf func(shelf *MusicShelfRenderer, inherited string)
	addItem := func(item *YoutubeiShelfContentsItem, label string) {
		parsed, _ := item.ParseItem(c.hl)
		song, ok := parsed.(*Song)
		if !ok || song.ID == "" {
			return
		}
		entries = append(entries, HistoryEntry{
			Song:          *song,
			PlayedText:    label,
			FeedbackToken: historyRemovalToken(item),
		})
	}
	addShelf = func(shelf *MusicShelfRenderer, inherited string) {
		label := inherited
		if shelf.Title != nil {
			if text := shelf.Title.FirstText(); text != "" {
				label = text
			}
		}
		if cont := shelfContinuation(shelf); cont != nil {
			branches = append(branches, historyBranch{token: cont.Token, label: label})
		}
		for i := range shelf.Contents {
			item := &shelf.Contents[i]
			if item.MusicShelfRenderer != nil {
				addShelf(item.MusicShelfRenderer, label)
				continue
			}
			addItem(item, label)
		}
	}
	addShelves := func(shelves []YoutubeiShelf, inherited string) {
		for _, shelf := range shelves {
			if shelf.MusicShelfRenderer != nil {
				addShelf(shelf.MusicShelfRenderer, inherited)
			}
		}
	}

	addShelves(resp.libraryShelves(), inheritedLabel)
	if sl := resp.librarySectionList(); sl != nil {
		for _, cont := range sl.Continuations {
			if token := cont.GetToken(); token != "" {
				branches = append(branches, historyBranch{token: token, label: inheritedLabel})
			}
		}
	}
	if cc := resp.ContinuationContents; cc != nil {
		if sl := cc.SectionListContinuation; sl != nil {
			addShelves(sl.Contents, inheritedLabel)
			for _, cont := range sl.Continuations {
				if token := cont.GetToken(); token != "" {
					branches = append(branches, historyBranch{token: token, label: inheritedLabel})
				}
			}
		}
		if shelf := cc.MusicShelfContinuation; shelf != nil {
			addShelf(shelf, inheritedLabel)
		}
		if shelf := cc.MusicPlaylistShelfContinuation; shelf != nil {
			addShelf(shelf, inheritedLabel)
		}
	}
	for _, action := range resp.OnResponseReceivedActions {
		if action.AppendContinuationItemsAction == nil {
			continue
		}
		label := inheritedLabel
		for i := range action.AppendContinuationItemsAction.ContinuationItems {
			item := &action.AppendContinuationItemsAction.ContinuationItems[i]
			if item.MusicShelfRenderer != nil {
				addShelf(item.MusicShelfRenderer, label)
				continue
			}
			if token := item.toContinuationToken(); token != "" {
				branches = append(branches, historyBranch{token: token, label: label})
				continue
			}
			addItem(item, label)
		}
	}
	return entries, branches
}

// historyRemovalToken returns the token that removes this entry from the
// account history, or an empty string when the menu carries none.
func historyRemovalToken(item *YoutubeiShelfContentsItem) string {
	if item == nil || item.MusicResponsiveListItemRenderer == nil || item.MusicResponsiveListItemRenderer.Menu == nil {
		return ""
	}
	for _, mi := range item.MusicResponsiveListItemRenderer.Menu.MenuRenderer.Items {
		if svc := mi.MenuServiceItemRenderer; svc != nil && svc.Icon != nil && svc.Icon.IconType == "REMOVE_FROM_HISTORY" {
			if token := svc.ServiceEndpoint.FeedbackToken(); token != "" {
				return token
			}
		}
		if toggle := mi.ToggleMenuServiceItemRenderer; toggle != nil {
			icon := toggle.Icon
			if icon == nil {
				icon = toggle.DefaultIcon
			}
			if icon != nil && icon.IconType == "REMOVE_FROM_HISTORY" {
				if token := toggle.DefaultServiceEndpoint.FeedbackToken(); token != "" {
					return token
				}
				if token := toggle.ToggledServiceEndpoint.FeedbackToken(); token != "" {
					return token
				}
			}
		}
	}
	return ""
}

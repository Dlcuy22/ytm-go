// Package ytm provides models and definitions for YouTube Music InnerTube requests and responses.
//
// Purpose:
//   Resolve playable audio streams for a track without shelling out to yt-dlp.
//
// Key Components:
//   - StreamFormat: one selectable audio representation from /player
//   - StreamOptions / AudioCodec: how a caller asks for a codec
//   - GetStream / GetStreamWithOptions: /player against the VISIONOS profile
//   - selectAudioFormat: the ranking that implements the codec preference
//
// Dependencies:
//   - context
//   - fmt
//   - net/url
//   - sort
//   - strconv
//   - strings
//   - time
//
// Error Types:
//   - ErrStreamNotFound: no audio format survived selection
//   - ErrContentNotAvailable: the track is not playable for this client
package ytm

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// AudioCodec names a container/codec family a caller can ask for. The values
// are deliberately coarse: a caller picks a family, and selectAudioFormat
// picks the best bitrate inside it.
type AudioCodec string

const (
	// CodecAuto prefers Opus in WebM and falls back to AAC in MP4. It is the
	// zero value, so an unset StreamOptions means "best available".
	CodecAuto AudioCodec = ""
	// CodecOpus is audio/webm; codecs="opus". The default in practice: 48 kHz
	// stereo at the highest bitrate YouTube offers for music.
	CodecOpus AudioCodec = "opus"
	// CodecAAC is audio/mp4; codecs="mp4a.*", the AAC family.
	CodecAAC AudioCodec = "aac"
)

// StreamOptions tunes stream resolution.
type StreamOptions struct {
	// Codec selects the container/codec family. Empty means CodecAuto.
	Codec AudioCodec

	// MaxBitrate caps the chosen format in bits per second. Zero means no cap.
	// It is applied after the codec filter, so a cap never silently switches
	// the codec family.
	MaxBitrate int

	// ClientName overrides the impersonated playback client. Empty uses
	// VISIONOS, which is the profile that returns direct media URLs. It exists
	// so a caller can benchmark an alternative without editing this package.
	ClientName string

	// Video also resolves the video renditions. They are kept out of Formats
	// because a music player wants audio, and because an adaptive video track
	// carries no audio: playing one alone gives silence.
	Video bool

	// MaxHeight caps the chosen video resolution in pixels. Zero means no cap.
	// It only filters: a cap that would leave nothing is ignored.
	MaxHeight int

	// VideoCodec prefers a video family when Video is set. It ranks rather than
	// filters, so a codec the endpoint did not offer falls back to the best
	// available rendition instead of failing the call.
	//
	// Preferring H264 is the way to get hardware decoding on older GPUs: many
	// decoders, and WebKitGTK, have no VP9 or AV1 support. YouTube serves avc1
	// only up to 1080p, so asking for it caps the resolution there.
	VideoCodec VideoCodec
}

// VideoCodec names a video family a caller can ask for.
type VideoCodec string

const (
	// VideoCodecAuto takes the highest resolution available, whatever family
	// that is. It is the zero value.
	VideoCodecAuto VideoCodec = ""
	// VideoCodecH264 is avc1, the family with the widest hardware and webview
	// support.
	VideoCodecH264 VideoCodec = "avc1"
	// VideoCodecVP9 is the WebM family YouTube serves at every resolution.
	VideoCodecVP9 VideoCodec = "vp9"
	// VideoCodecAV1 is the most efficient family, and the least widely
	// decodable in hardware.
	VideoCodecAV1 VideoCodec = "av01"
)

// StreamFormat is one audio representation from a /player response.
//
// It is a flat value type on purpose: it is serialised into caches and handed
// to a downloader, so it must not point back into the response tree.
type StreamFormat struct {
	// Itag is YouTube's format identifier (251 is the usual Opus music rung).
	Itag int `json:"itag"`
	// MimeType is the full MIME type, codecs parameter included, exactly as the
	// endpoint reported it.
	MimeType string `json:"mime_type"`
	// Codec is the coarse family derived from MimeType: "opus" or "aac".
	Codec AudioCodec `json:"codec"`
	// Bitrate is the average bitrate in bits per second.
	Bitrate int `json:"bitrate"`
	// SampleRate and Channels describe the decoded audio.
	SampleRate int `json:"sample_rate,omitempty"`
	Channels   int `json:"channels,omitempty"`
	// ContentLength is the byte size of the representation, or 0 when unknown.
	ContentLength int64 `json:"content_length,omitempty"`
	// URL is the signed media URL. It is already authorised for this client:
	// no signature cipher and no PO token apply.
	//
	// One gotcha travels with this URL: googlevideo throttles a GET that has no
	// Range header to roughly 32 KiB/s. Always request it with a Range, even
	// for the whole file ("bytes=0-"), which measured ~80x faster on the same
	// track. See cmd/e2e for the measured numbers.
	URL string `json:"url"`
	// ExpiresAt is when URL stops working. Signed URLs are also bound to the
	// requesting IP, so a cached StreamFormat is only reusable from the same
	// host and before this instant.
	ExpiresAt time.Time `json:"expires_at,omitempty"`
}

// Expired reports whether the signed URL is past its expiry. An unknown expiry
// (zero time) is treated as not expired, because the endpoint did not say.
func (f StreamFormat) Expired(now time.Time) bool {
	return !f.ExpiresAt.IsZero() && now.After(f.ExpiresAt)
}

// VideoFormat is one video representation from a /player response.
type VideoFormat struct {
	// Itag is YouTube's format identifier (137 is the usual 1080p H.264 rung).
	Itag int `json:"itag"`
	// MimeType is the full MIME type, codecs parameter included.
	MimeType string `json:"mime_type"`
	// Codec is the coarse family derived from MimeType: "vp9", "av01" or "avc1".
	Codec string `json:"codec"`
	// Width, Height and Fps describe the rendition.
	Width  int `json:"width,omitempty"`
	Height int `json:"height,omitempty"`
	Fps    int `json:"fps,omitempty"`
	// QualityLabel is the label the endpoint printed, such as "720p".
	QualityLabel string `json:"quality_label,omitempty"`
	// Bitrate is the average bitrate in bits per second.
	Bitrate int `json:"bitrate"`
	// ContentLength is the byte size of the representation, or 0 when unknown.
	ContentLength int64 `json:"content_length,omitempty"`
	// URL is the signed media URL, already authorised for this client.
	URL string `json:"url"`
	// ExpiresAt is when URL stops working.
	ExpiresAt time.Time `json:"expires_at,omitempty"`
	// Muxed reports that this rendition also carries audio, so it plays on its
	// own. Every adaptive video track is video-only and needs a separate audio
	// stream alongside it.
	Muxed bool `json:"muxed,omitempty"`
}

// Expired reports whether the signed URL is past its expiry.
func (f VideoFormat) Expired(now time.Time) bool {
	return !f.ExpiresAt.IsZero() && now.After(f.ExpiresAt)
}

// Streams is the resolved playback information for one track.
type Streams struct {
	// VideoID is the track the formats belong to.
	VideoID string `json:"video_id"`
	// Title, Author and DurationMs come from videoDetails and are convenient
	// for a UI that has only an ID to start from.
	Title      string `json:"title,omitempty"`
	Author     string `json:"author,omitempty"`
	DurationMs int64  `json:"duration_ms,omitempty"`
	// HLSManifestURL is set when the endpoint offered an HLS master playlist.
	// It is a fallback transport, not the default: the direct URL is cheaper.
	HLSManifestURL string `json:"hls_manifest_url,omitempty"`
	// Formats are every audio format the endpoint returned, best first under
	// the requested preference. The selected one is Formats[0] when non-empty.
	Formats []StreamFormat `json:"formats,omitempty"`
	// VideoFormats is every video rendition, best first, and is only populated
	// when StreamOptions.Video was set.
	VideoFormats []VideoFormat `json:"video_formats,omitempty"`
}

// Best returns the format selection settled on, which is the first entry.
func (s *Streams) Best() (StreamFormat, bool) {
	if s == nil || len(s.Formats) == 0 {
		return StreamFormat{}, false
	}
	return s.Formats[0], true
}

// BestVideo returns the video rendition selection settled on, which is the
// first entry. It reports false when VideoFormats is empty.
func (s *Streams) BestVideo() (VideoFormat, bool) {
	if s == nil || len(s.VideoFormats) == 0 {
		return VideoFormat{}, false
	}
	return s.VideoFormats[0], true
}

// AudioFor returns the audio track that has to be played alongside a video
// rendition. A muxed rendition already carries its own audio, so it reports
// false and the caller plays it alone.
func (s *Streams) AudioFor(v VideoFormat) (StreamFormat, bool) {
	if v.Muxed {
		return StreamFormat{}, false
	}
	return s.Best()
}

// playerResponse is the slice of the /player body streaming needs. Everything
// else the endpoint sends is ignored, which keeps this decoupled from the
// catalogue models.
type playerResponse struct {
	PlayabilityStatus struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
	} `json:"playabilityStatus"`
	StreamingData struct {
		Formats         []playerFormat `json:"formats"`
		AdaptiveFormats []playerFormat `json:"adaptiveFormats"`
		HLSManifestURL  string         `json:"hlsManifestUrl"`
	} `json:"streamingData"`
	VideoDetails struct {
		VideoID       string `json:"videoId"`
		Title         string `json:"title"`
		Author        string `json:"author"`
		LengthSeconds string `json:"lengthSeconds"`
	} `json:"videoDetails"`
}

// playerFormat is one entry of formats/adaptiveFormats. Only the fields stream
// selection reads are declared.
//
// The numeric fields use flexInt/flexInt64 because YouTube is inconsistent
// about their JSON type: audioSampleRate arrives as a string on some formats
// and a number on others, and contentLength is a string on every format. A
// plain int field makes the whole response fail to unmarshal.
type playerFormat struct {
	Itag          flexInt   `json:"itag"`
	URL           string    `json:"url"`
	MimeType      string    `json:"mimeType"`
	Bitrate       flexInt   `json:"bitrate"`
	ContentLength flexInt64 `json:"contentLength"`
	AudioSampleRt flexInt   `json:"audioSampleRate"`
	AudioChannels flexInt   `json:"audioChannels"`
	// Width is present only on video formats, which is how audio is told apart
	// when the MIME type is ambiguous.
	Width flexInt `json:"width"`
	// Height, Fps and QualityLabel describe a video rendition and are absent on
	// audio-only formats.
	Height       flexInt `json:"height"`
	Fps          flexInt `json:"fps"`
	QualityLabel string  `json:"qualityLabel"`
	// SignatureCipher means the URL is not directly usable. This package does
	// not implement the cipher, so such a format is dropped rather than
	// returned half-usable.
	SignatureCipher string `json:"signatureCipher"`
}

// flexInt is an int that accepts a JSON number or a numeric string. An absent
// or unparseable value becomes 0, which callers already treat as unknown.
type flexInt int

func (f *flexInt) UnmarshalJSON(data []byte) error {
	n, err := parseFlexibleInt(data)
	if err != nil {
		return nil // unknown, not fatal: the field is advisory
	}
	*f = flexInt(n)
	return nil
}

// flexInt64 is flexInt for 64-bit values such as contentLength.
type flexInt64 int64

func (f *flexInt64) UnmarshalJSON(data []byte) error {
	n, err := parseFlexibleInt(data)
	if err != nil {
		return nil
	}
	*f = flexInt64(n)
	return nil
}

// parseFlexibleInt accepts a bare number, a quoted number, or null.
func parseFlexibleInt(data []byte) (int64, error) {
	s := strings.TrimSpace(string(data))
	if s == "" || s == "null" {
		return 0, fmt.Errorf("empty")
	}
	s = strings.Trim(s, `"`)
	if s == "" {
		return 0, fmt.Errorf("empty")
	}
	return strconv.ParseInt(s, 10, 64)
}

// StreamSolver resolves active player metadata and JavaScript URL challenges
// (n-parameter and signatureCipher) needed by authenticated web playback.
// Implementations live outside this package so ytm-go stays free of JS
// engine dependencies.
type StreamSolver interface {
	// PlayerMeta returns the active base.js player URL and its
	// signatureTimestamp (sts) integer.
	PlayerMeta(ctx context.Context) (playerURL string, sts int, err error)
	// Solve transforms n-challenge and signatureCipher values for playerURL.
	// Missing challenge slices may be nil or empty.
	Solve(ctx context.Context, playerURL string, n []string, sig []string) (nSolved map[string]string, sigSolved map[string]string, err error)
}

/*
GetStream resolves the playable audio stream for a song ID using the default
preference: the highest-bitrate Opus format in WebM.

    params:
          ctx: execution context
          songID: YouTube track ID (an "MPED" prefix is stripped)
    returns:
          *Streams: resolved formats, best first
          error: network, parsing, or availability error
*/
func (c *Client) GetStream(ctx context.Context, songID string) (*Streams, error) {
	return c.GetStreamWithOptions(ctx, songID, StreamOptions{})
}

/*
GetStreamWithOptions resolves playable audio streams for a song ID.

The request is made with the VISIONOS client context, which is the profile that
currently answers with plain media URLs. It is anonymous by design: the profile
cannot log in, so this call never sends the account cookie and works the same
whether or not SetAuth was called.

    params:
          ctx: execution context
          songID: YouTube track ID (an "MPED" prefix is stripped)
          opts: codec preference and bitrate cap
    returns:
          *Streams: resolved formats, best first
          error: network, parsing, or availability error
*/
func (c *Client) GetStreamWithOptions(ctx context.Context, songID string, opts StreamOptions) (*Streams, error) {
	songID = CleanSongID(songID)
	if songID == "" {
		return nil, fmt.Errorf("ytm: GetStream requires a song ID")
	}

	clientCtx := GetContextVisionOS(c.hl)
	authed := false
	var playerURL string
	var sts int
	if opts.ClientName != "" {
		if opts.ClientName == "WEB_REMIX" {
			clientCtx = GetContextWebRemix(c.hl)
			clientCtx.ClientID = "67"
			authed = c.auth != nil
			if c.streamSolver != nil {
				var metaErr error
				playerURL, sts, metaErr = c.streamSolver.PlayerMeta(ctx)
				if metaErr != nil {
					return nil, metaErr
				}
			}
		} else {
			clientCtx.ClientName = opts.ClientName
			clientCtx.ClientID = ""
		}
	}

	payload := buildPlayerPayload(songID, sts)
	var resp playerResponse
	err := c.doInnerTube(ctx, "player", clientCtx, payload, authed, &resp)
	if err != nil {
		return nil, err
	}

	if opts.ClientName == "WEB_REMIX" && resp.PlayabilityStatus.Status == "OK" && c.streamSolver != nil {
		if solveErr := resolveResponseChallenges(ctx, c.streamSolver, playerURL, &resp); solveErr != nil {
			return nil, solveErr
		}
	}

	if resp.PlayabilityStatus.Status == "LOGIN_REQUIRED" && opts.ClientName == "" {
		fallbacks := []ClientContext{
			GetContextIOS(c.hl),
			GetContextAndroid(c.hl),
		}
		for _, fbCtx := range fallbacks {
			var fbResp playerResponse
			if fbErr := c.doInnerTube(ctx, "player", fbCtx, payload, false, &fbResp); fbErr != nil {
				continue
			}
			if fbResp.PlayabilityStatus.Status != "OK" {
				continue
			}
			if out, parseErr := parsePlayerResponse(songID, &fbResp, opts); parseErr == nil {
				return out, nil
			}
		}

		if c.auth != nil && c.streamSolver != nil {
			return c.getStreamAuthedWebRemix(ctx, songID, opts)
		}
	}

	return parsePlayerResponse(songID, &resp, opts)
}

func buildPlayerPayload(songID string, sts int) map[string]any {
	payload := map[string]any{
		"videoId":        songID,
		"contentCheckOk": true,
		"racyCheckOk":    true,
	}
	if sts > 0 {
		payload["playbackContext"] = map[string]any{
			"contentPlaybackContext": map[string]any{
				"signatureTimestamp": sts,
			},
		}
	}
	return payload
}

func (c *Client) getStreamAuthedWebRemix(ctx context.Context, songID string, opts StreamOptions) (*Streams, error) {
	playerURL, sts, err := c.streamSolver.PlayerMeta(ctx)
	if err != nil {
		return nil, err
	}
	webCtx := GetContextWebRemix(c.hl)
	webCtx.ClientID = "67"
	var resp playerResponse
	if err := c.doInnerTube(ctx, "player", webCtx, buildPlayerPayload(songID, sts), true, &resp); err != nil {
		return nil, err
	}
	if resp.PlayabilityStatus.Status == "OK" {
		if err := resolveResponseChallenges(ctx, c.streamSolver, playerURL, &resp); err != nil {
			return nil, err
		}
	}
	return parsePlayerResponse(songID, &resp, opts)
}

func parseCipherParams(cipher string) (rawURL, sVal, sp string, ok bool) {
	cqs, err := url.ParseQuery(cipher)
	if err != nil {
		return "", "", "", false
	}
	rawURL = cqs.Get("url")
	sVal = cqs.Get("s")
	sp = cqs.Get("sp")
	if sp == "" {
		sp = "sig"
	}
	return rawURL, sVal, sp, rawURL != "" && sVal != ""
}

func resolveResponseChallenges(ctx context.Context, solver StreamSolver, playerURL string, resp *playerResponse) error {
	if solver == nil || playerURL == "" || resp == nil {
		return nil
	}
	nSeen := make(map[string]struct{})
	sigSeen := make(map[string]struct{})
	collect := func(list []playerFormat) {
		for _, f := range list {
			rawURL := f.URL
			if f.SignatureCipher != "" {
				var sVal string
				var ok bool
				rawURL, sVal, _, ok = parseCipherParams(f.SignatureCipher)
				if !ok {
					continue
				}
				sigSeen[sVal] = struct{}{}
			}
			if rawURL == "" {
				continue
			}
			u, err := url.Parse(rawURL)
			if err != nil {
				continue
			}
			if nVal := u.Query().Get("n"); nVal != "" {
				nSeen[nVal] = struct{}{}
			}
		}
	}
	collect(resp.StreamingData.Formats)
	collect(resp.StreamingData.AdaptiveFormats)

	if len(nSeen) == 0 && len(sigSeen) == 0 {
		return nil
	}

	nList := make([]string, 0, len(nSeen))
	for k := range nSeen {
		nList = append(nList, k)
	}
	sigList := make([]string, 0, len(sigSeen))
	for k := range sigSeen {
		sigList = append(sigList, k)
	}

	nSolved, sigSolved, err := solver.Solve(ctx, playerURL, nList, sigList)
	if err != nil {
		return fmt.Errorf("ytm: solve stream challenges: %w", err)
	}

	rewrite := func(list []playerFormat) {
		for i := range list {
			f := &list[i]
			rawURL := f.URL
			var sp, solvedSig string
			isCipher := f.SignatureCipher != ""
			if isCipher {
				var sVal string
				var ok bool
				rawURL, sVal, sp, ok = parseCipherParams(f.SignatureCipher)
				if !ok {
					continue
				}
				solvedSig = sigSolved[sVal]
				if solvedSig == "" {
					continue
				}
			}
			if rawURL == "" {
				continue
			}
			u, err := url.Parse(rawURL)
			if err != nil {
				continue
			}
			q := u.Query()
			changed := isCipher
			if isCipher {
				q.Set(sp, solvedSig)
			}
			if nVal := q.Get("n"); nVal != "" {
				if solvedN := nSolved[nVal]; solvedN != "" {
					q.Set("n", solvedN)
					changed = true
				}
			}
			if changed {
				u.RawQuery = q.Encode()
				f.URL = u.String()
				f.SignatureCipher = ""
			}
		}
	}
	rewrite(resp.StreamingData.Formats)
	rewrite(resp.StreamingData.AdaptiveFormats)
	return nil
}

func parsePlayerResponse(songID string, resp *playerResponse, opts StreamOptions) (*Streams, error) {
	status := resp.PlayabilityStatus.Status
	if status != "OK" {
		// UNPLAYABLE and LOGIN_REQUIRED are the two ways a track is refused.
		// The reason string is the only useful detail the endpoint gives.
		if resp.PlayabilityStatus.Reason != "" {
			return nil, fmt.Errorf("%w: %s: %s", ErrContentNotAvailable, status, resp.PlayabilityStatus.Reason)
		}
		return nil, fmt.Errorf("%w: %s", ErrContentNotAvailable, status)
	}

	out := &Streams{
		VideoID:        firstNonEmpty(resp.VideoDetails.VideoID, songID),
		Title:          resp.VideoDetails.Title,
		Author:         resp.VideoDetails.Author,
		HLSManifestURL: resp.StreamingData.HLSManifestURL,
	}
	if secs, err := strconv.ParseInt(resp.VideoDetails.LengthSeconds, 10, 64); err == nil {
		out.DurationMs = secs * 1000
	}

	all := make([]playerFormat, 0, len(resp.StreamingData.Formats)+len(resp.StreamingData.AdaptiveFormats))
	all = append(all, resp.StreamingData.Formats...)
	all = append(all, resp.StreamingData.AdaptiveFormats...)

	candidates := make([]StreamFormat, 0, len(all))
	for _, f := range all {
		if sf, ok := toStreamFormat(f); ok {
			candidates = append(candidates, sf)
		}
	}
	if len(candidates) == 0 && !opts.Video {
		return nil, ErrStreamNotFound
	}

	out.Formats = selectAudioFormat(candidates, opts)

	if opts.Video {
		// The muxed entries live in streamingData.formats and the adaptive ones
		// in streamingData.adaptiveFormats; only the former carry audio.
		video := make([]VideoFormat, 0, len(all))
		for i, f := range all {
			vf, ok := toVideoFormat(f, i < len(resp.StreamingData.Formats))
			if ok {
				video = append(video, vf)
			}
		}
		out.VideoFormats = selectVideoFormat(video, opts)
	}

	if len(out.Formats) == 0 && len(out.VideoFormats) == 0 {
		return nil, ErrStreamNotFound
	}

	return out, nil
}

// toStreamFormat converts one raw format to a StreamFormat, reporting false for
// entries that are not directly playable audio.
func toStreamFormat(f playerFormat) (StreamFormat, bool) {
	if f.URL == "" || f.SignatureCipher != "" {
		// A ciphered format needs the JS player to unwrap; this package does not
		// do that, so it is not offered as if it were ready to use.
		return StreamFormat{}, false
	}
	if !strings.HasPrefix(f.MimeType, "audio/") {
		return StreamFormat{}, false
	}
	if f.Width != 0 {
		// A muxed A/V format is not what a music player wants.
		return StreamFormat{}, false
	}

	sf := StreamFormat{
		Itag:          int(f.Itag),
		MimeType:      f.MimeType,
		Codec:         codecOf(f.MimeType),
		Bitrate:       int(f.Bitrate),
		SampleRate:    int(f.AudioSampleRt),
		Channels:      int(f.AudioChannels),
		ContentLength: int64(f.ContentLength),
		URL:           f.URL,
		ExpiresAt:     expiryOf(f.URL),
	}
	return sf, true
}

// codecOf maps a MIME type to the coarse family a caller asks for.
func codecOf(mimeType string) AudioCodec {
	lower := strings.ToLower(mimeType)
	switch {
	case strings.Contains(lower, "opus"):
		return CodecOpus
	case strings.Contains(lower, "mp4a"), strings.Contains(lower, "aac"):
		return CodecAAC
	default:
		return AudioCodec(lower)
	}
}

// toVideoFormat converts one raw format to a VideoFormat, reporting false for
// entries that are not directly playable video.
//
// muxed says the entry came from streamingData.formats, which is the only place
// a rendition carrying both streams can appear.
func toVideoFormat(f playerFormat, muxed bool) (VideoFormat, bool) {
	if f.URL == "" || f.SignatureCipher != "" {
		return VideoFormat{}, false
	}
	if !strings.HasPrefix(f.MimeType, "video/") && f.Width == 0 {
		return VideoFormat{}, false
	}

	vf := VideoFormat{
		Itag:          int(f.Itag),
		MimeType:      f.MimeType,
		Codec:         videoCodecOf(f.MimeType),
		Width:         int(f.Width),
		Height:        int(f.Height),
		Fps:           int(f.Fps),
		QualityLabel:  f.QualityLabel,
		Bitrate:       int(f.Bitrate),
		ContentLength: int64(f.ContentLength),
		URL:           f.URL,
		ExpiresAt:     expiryOf(f.URL),
		Muxed:         muxed,
	}
	return vf, true
}

// videoCodecOf names the video family in a MIME type.
func videoCodecOf(mimeType string) string {
	lower := strings.ToLower(mimeType)
	switch {
	case strings.Contains(lower, "av01"):
		return "av01"
	case strings.Contains(lower, "vp9"), strings.Contains(lower, "vp09"):
		return "vp9"
	case strings.Contains(lower, "vp8"):
		return "vp8"
	case strings.Contains(lower, "avc1"), strings.Contains(lower, "h264"):
		return "avc1"
	default:
		return lower
	}
}

// selectVideoFormat orders renditions by the requested preference and applies
// the MaxHeight cap. It always returns a copy: the caller's slice is not
// reordered.
//
// Ranking, in order:
//  1. codec family, by the preference in opts
//  2. height, descending
//  3. frame rate, descending
//  4. bitrate, descending
//  5. muxed first, so an equal rendition needs no second stream
//
// MaxHeight filters before ranking, but only if it leaves something: a cap that
// would empty the list is ignored rather than failing the call.
func selectVideoFormat(candidates []VideoFormat, opts StreamOptions) []VideoFormat {
	pool := make([]VideoFormat, len(candidates))
	copy(pool, candidates)

	if opts.MaxHeight > 0 {
		capped := make([]VideoFormat, 0, len(pool))
		for _, f := range pool {
			if f.Height > 0 && f.Height <= opts.MaxHeight {
				capped = append(capped, f)
			}
		}
		if len(capped) > 0 {
			pool = capped
		}
	}

	rank := videoCodecRank(opts.VideoCodec)
	sort.SliceStable(pool, func(i, j int) bool {
		ri, rj := rank(pool[i].Codec), rank(pool[j].Codec)
		if ri != rj {
			return ri < rj
		}
		if pool[i].Height != pool[j].Height {
			return pool[i].Height > pool[j].Height
		}
		if pool[i].Fps != pool[j].Fps {
			return pool[i].Fps > pool[j].Fps
		}
		if pool[i].Bitrate != pool[j].Bitrate {
			return pool[i].Bitrate > pool[j].Bitrate
		}
		if pool[i].Muxed != pool[j].Muxed {
			return pool[i].Muxed
		}
		return pool[i].Itag < pool[j].Itag
	})
	return pool
}

// videoCodecRank returns a score for one video family under a preference. A
// lower score is better, so the sort is ascending.
//
// Auto scores every family equally, which leaves resolution to decide. That
// keeps the default predictable, and it means a caller who needs a decodable
// family has to say so: on a GPU without a VP9 decoder, auto can pick a
// rendition nothing can play in hardware.
func videoCodecRank(want VideoCodec) func(string) int {
	order := []VideoCodec{}
	switch want {
	case VideoCodecH264, VideoCodecVP9, VideoCodecAV1:
		order = []VideoCodec{want}
	}
	return func(got string) int {
		for i, c := range order {
			if got == string(c) {
				return i
			}
		}
		return len(order)
	}
}

// expiryOf reads the expire parameter out of a signed media URL. It returns the
// zero time when the parameter is absent or unparseable.
func expiryOf(raw string) time.Time {
	u, err := url.Parse(raw)
	if err != nil {
		return time.Time{}
	}
	value := u.Query().Get("expire")
	if value == "" {
		return time.Time{}
	}
	secs, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return time.Time{}
	}
	return time.Unix(secs, 0)
}

// selectAudioFormat orders candidates by the requested preference. It always
// returns a copy: the caller's slice is not reordered.
//
// Ranking, in order:
//  1. codec family, by the preference in opts
//  2. bitrate, descending
//  3. sample rate, descending, as a tie-break between equal bitrates
//
// A MaxBitrate cap is applied as a filter before ranking, but only if it leaves
// at least one format; otherwise the cap is ignored rather than failing the
// call, because a playable stream beats no stream.
func selectAudioFormat(candidates []StreamFormat, opts StreamOptions) []StreamFormat {
	pool := make([]StreamFormat, len(candidates))
	copy(pool, candidates)

	if opts.MaxBitrate > 0 {
		capped := make([]StreamFormat, 0, len(pool))
		for _, f := range pool {
			if f.Bitrate > 0 && f.Bitrate <= opts.MaxBitrate {
				capped = append(capped, f)
			}
		}
		if len(capped) > 0 {
			pool = capped
		}
	}

	rank := codecRank(opts.Codec)
	sort.SliceStable(pool, func(i, j int) bool {
		ri, rj := rank(pool[i].Codec), rank(pool[j].Codec)
		if ri != rj {
			return ri < rj
		}
		if pool[i].Bitrate != pool[j].Bitrate {
			return pool[i].Bitrate > pool[j].Bitrate
		}
		if pool[i].SampleRate != pool[j].SampleRate {
			return pool[i].SampleRate > pool[j].SampleRate
		}
		return pool[i].Itag < pool[j].Itag
	})
	return pool
}

// codecRank returns a score for one codec under a preference. A lower score is
// better, so the sort is ascending.
func codecRank(want AudioCodec) func(AudioCodec) int {
	order := []AudioCodec{CodecOpus, CodecAAC}
	switch want {
	case CodecOpus, CodecAAC:
		order = []AudioCodec{want}
	default:
		// CodecAuto: Opus first because it is the higher-quality music encode
		// and decodes natively at 48 kHz in this project.
	}
	return func(got AudioCodec) int {
		for i, c := range order {
			if got == c {
				return i
			}
		}
		return len(order)
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

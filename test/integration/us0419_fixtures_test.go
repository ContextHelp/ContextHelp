package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	gohttp "net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pipesteps "github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/representation"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

const us0419RollingVTT = `WEBVTT
Kind: captions
Language: en

00:00:00.000 --> 00:00:03.200 align:start position:0%
Welcome<00:00:00.500><c> to</c><00:00:01.000><c> the</c><00:00:01.500><c> systems</c><00:00:02.000><c> workshop.</c>

00:00:03.200 --> 00:00:03.210 align:start position:0%
Welcome to the systems workshop.

00:00:03.210 --> 00:00:07.500 align:start position:0%
Welcome to the systems workshop.
Today<00:00:04.000><c> we</c><00:00:04.500><c> cover</c><00:00:05.000><c> local</c><00:00:06.000><c> transcripts.</c>

00:00:07.500 --> 00:00:11.000 align:start position:0%
Today we cover local transcripts.
Every<00:00:08.500><c> quote</c><00:00:09.000><c> keeps</c><00:00:09.500><c> its</c><00:00:10.000><c> timestamp.</c>
`

func doUS0419JSON(t *testing.T, method, target string, payload any) (*gohttp.Response, []byte) {
	t.Helper()
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		require.NoError(t, err)
		body = bytes.NewReader(b)
	}
	req, err := gohttp.NewRequest(method, target, body)
	require.NoError(t, err)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := gohttp.DefaultClient.Do(req)
	require.NoError(t, err)
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	_ = resp.Body.Close()
	return resp, raw
}

func us0419AudioBytes() []byte {
	return append([]byte("ID3\x03\x00\x00"), bytes.Repeat([]byte("podcast-audio-frame"), 24)...)
}

func newUS0419PodcastServer(t *testing.T, rssLang, guid string, audioPayload []byte) (*httptest.Server, string, *atomic.Int32) {
	t.Helper()
	var audioHits atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(gohttp.HandlerFunc(func(w gohttp.ResponseWriter, r *gohttp.Request) {
		switch r.URL.Path {
		case "/feed.xml":
			w.Header().Set("Content-Type", "application/rss+xml")
			_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd">
  <channel>
    <title>Science Cast</title>
    <language>%s</language>
    <item>
      <guid>%s</guid>
      <title>Distributed Systems Episode</title>
      <link>%s/episodes/%s</link>
      <description>&lt;p&gt;HTML show notes kept in metadata.&lt;/p&gt;</description>
      <enclosure url="%s/audio/%s.mp3" type="audio/mpeg" length="%d"/>
    </item>
  </channel>
</rss>`, rssLang, guid, srv.URL, guid, srv.URL, guid, len(audioPayload))
		case "/audio/" + guid + ".mp3":
			audioHits.Add(1)
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(audioPayload)
		default:
			gohttp.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, srv.URL + "/feed.xml", &audioHits
}

func newUS0419YouTubeAtomServer(t *testing.T, videoID, title, mediaDesc string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(gohttp.HandlerFunc(func(w gohttp.ResponseWriter, _ *gohttp.Request) {
		w.Header().Set("Content-Type", "application/atom+xml")
		_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom"
      xmlns:yt="http://www.youtube.com/xml/schemas/2015"
      xmlns:media="http://search.yahoo.com/mrss/">
  <title>Systems Lab</title>
  <yt:channelId>%s</yt:channelId>
  <entry>
    <id>yt:video:%s</id>
    <yt:videoId>%s</yt:videoId>
    <yt:channelId>%s</yt:channelId>
    <title>%s</title>
    <link rel="alternate" href="https://www.youtube.com/watch?v=%s"/>
    <published>2025-05-12T10:00:00+00:00</published>
    <media:group>
      <media:description>%s</media:description>
      <media:thumbnail url="https://i.ytimg.com/vi/%s/hqdefault.jpg" width="480" height="360"/>
    </media:group>
  </entry>
</feed>`, us0419ChannelID, videoID, videoID, us0419ChannelID, title, videoID, mediaDesc, videoID)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newUS0419YouTubeVTTRunner(t *testing.T, videoID, metaJSON, vttBody string, calls *[][]string) providers.CommandRunner {
	t.Helper()
	var mu sync.Mutex
	return func(_ context.Context, name string, args ...string) (string, string, int, error) {
		mu.Lock()
		if calls != nil {
			*calls = append(*calls, append([]string{name}, args...))
		}
		mu.Unlock()
		if slices.Equal(args, []string{us0419VersionFlag}) {
			return us0419YTDLPVer, "", 0, nil
		}
		if slices.Contains(args, "-J") {
			return metaJSON, "", 0, nil
		}
		if vttBody != "" {
			if idx := slices.Index(args, "-o"); idx >= 0 && idx+1 < len(args) {
				dir := filepath.Dir(args[idx+1])
				if err := os.WriteFile(filepath.Join(dir, videoID+".en.vtt"), []byte(vttBody), 0o600); err != nil {
					return "", err.Error(), 1, err
				}
			}
		}
		return "", "", 0, nil
	}
}

func subscribeAndSyncUS0419(t *testing.T, env *us0419Env, feedURL, format, medium, profile string, wantJobs int) (*service.CreateFeedResult, []*storage.Job) {
	t.Helper()
	res, err := env.svc.CreateFeedWithResult(ownerCtx(), feedURL, format, service.FeedOptions{
		Medium:    medium,
		ProfileID: profile,
	})
	require.NoError(t, err)
	_, err = env.svc.SyncFeed(ownerCtx(), res.Feed.ID)
	require.NoError(t, err)
	allJobs := env.drainJobs(t, wantJobs)
	for _, j := range allJobs {
		require.Equal(t, storage.JobCompleted, j.Status, "job %s failed: %s", j.Pipeline, j.Error)
	}
	return res, allJobs
}

func assertUS0419TranscriptSegments(t *testing.T, obj *storage.KnowledgeObject, wantTexts []string, wantStartMS []int64) {
	t.Helper()
	rawSegs, ok := obj.Metadata[pipesteps.MetaTranscriptSegments].([]any)
	require.True(t, ok, "expected transcript_segments metadata slice, got %#v", obj.Metadata[pipesteps.MetaTranscriptSegments])
	require.Len(t, rawSegs, len(wantTexts))
	runes := []rune(obj.RawContent)
	for i, want := range wantTexts {
		seg := rawSegs[i].(map[string]any)
		sr := int(seg["start_rune"].(float64))
		er := int(seg["end_rune"].(float64))
		require.True(t, sr >= 0 && er <= len(runes), "segment %d out of bounds [%d:%d] vs %d", i, sr, er, len(runes))
		assert.Equal(t, want, string(runes[sr:er]), "segment %d rune slice mismatch", i)
		assert.Equal(t, wantStartMS[i], int64(seg["start_ms"].(float64)), "segment %d start_ms mismatch", i)
		assert.Greater(t, int64(seg["end_ms"].(float64)), wantStartMS[i], "segment %d end_ms must exceed start_ms", i)
	}
}

func assertUS0419TranscriptGraphNodes(t *testing.T, obj *storage.KnowledgeObject, wantOrigin string, wantCount int) {
	t.Helper()
	require.NotNil(t, obj.Graph)
	var found []storage.GraphNode
	for _, n := range representation.Ordered(obj.Graph) {
		if meta, ok := representation.MetaOf(n); ok && meta.Kind == representation.Transcript {
			found = append(found, n)
		}
	}
	require.Len(t, found, wantCount)
	for i, n := range found {
		meta, ok := representation.MetaOf(n)
		require.True(t, ok, "transcript node %d missing representation metadata", i)
		require.NotNil(t, meta.StartMS)
		require.NotNil(t, meta.EndMS)
		if wantOrigin != "" {
			assert.Equal(t, wantOrigin, meta.Origin)
		}
	}
}

func assertUS0419KnowledgeExtracted(t *testing.T, driver storage.StorageDriver, wantPipeline string) {
	t.Helper()
	ctx := ownerCtx()
	objs, _, err := driver.Objects().List(ctx, storage.ObjectFilter{Status: "all", Limit: 10})
	require.NoError(t, err)
	require.Len(t, objs, 1, "expected 1 persisted object for pipeline %s", wantPipeline)

	obj, err := driver.Objects().Get(ctx, objs[0].ID)
	require.NoError(t, err)
	assert.Equal(t, wantPipeline, obj.Pipeline)
	assert.Equal(t, us0419LangEN, obj.Metadata[pipesteps.MetaDocLanguage])

	hasMention := false
	for _, u := range obj.Mentions {
		if u.String() == us0419EntityURI {
			hasMention = true
			break
		}
	}
	assert.True(t, hasMention, "expected mention %s on %s, got %v", us0419EntityURI, wantPipeline, obj.Mentions)

	labels, err := driver.Entities().Labels(ctx, us0419EntitySlug)
	require.NoError(t, err)
	assert.True(t, slices.ContainsFunc(labels, func(l storage.EntityLabel) bool {
		return l.Label == us0419EntityName && l.Lang == us0419LangEN && l.SourceObjectID == obj.ID
	}))

	claims := obj.Claims()
	require.NotEmpty(t, claims, "expected extracted claims for %s", wantPipeline)
	assert.True(t, claims[0].Verify(obj.RawContent))
	assert.Equal(t, us0419ClaimQuote, claims[0].Quote)
	assert.Contains(t, claims[0].Entities, us0419EntitySlug)

	ccs, ok := driver.Objects().(storage.ClaimCandidateStore)
	require.True(t, ok)
	refs, err := ccs.ClaimsByEntity(ctx, []string{us0419EntitySlug}, "exclude-other", 10)
	require.NoError(t, err)
	assert.True(t, slices.ContainsFunc(refs, func(r storage.ClaimRef) bool {
		return r.ClaimID == claims[0].ID && r.ObjectID == obj.ID
	}))
}

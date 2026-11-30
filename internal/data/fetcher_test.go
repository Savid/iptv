package data

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

const testM3U = `#EXTM3U
#EXTINF:-1 tvg-id="espn.us" group-title="US Sports",US: ESPN
http://stream.example/espn
#EXTINF:-1 group-title="US News",US: CNN
http://stream.example/cnn
`

// testM3UWithEvent adds a channel no guide knows, with a dead provider tvg-id.
const testM3UWithEvent = testM3U + `#EXTINF:-1 tvg-id="wnba/event2" group-title="WNBA",WNBA 02: No Event Scheduled
http://stream.example/wnba2
`

const testEPG = `<?xml version="1.0" encoding="UTF-8"?>
<tv>
  <channel id="espn.us"><display-name>ESPN</display-name></channel>
  <channel id="cnn.us"><display-name>CNN</display-name></channel>
  <programme channel="espn.us" start="20261130100000 +0000" stop="20261130110000 +0000"><title>SportsCenter</title></programme>
  <programme channel="cnn.us" start="20261130100000 +0000" stop="20261130110000 +0000"><title>News</title></programme>
</tv>`

func gz(t *testing.T, s string) []byte {
	t.Helper()

	var buf bytes.Buffer

	w := gzip.NewWriter(&buf)
	_, err := w.Write([]byte(s))
	require.NoError(t, err)
	require.NoError(t, w.Close())

	return buf.Bytes()
}

func quietLogger() logrus.FieldLogger {
	log := logrus.New()
	log.SetOutput(io.Discard)

	return log
}

func TestFetchAll_PlainGzipAndGzFile(t *testing.T) {
	gzEPG := gz(t, testEPG)

	mux := http.NewServeMux()
	mux.HandleFunc("/playlist.m3u", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, testM3U) })
	mux.HandleFunc("/plain.xml", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, testEPG) })
	mux.HandleFunc("/encoded.xml", func(w http.ResponseWriter, r *http.Request) {
		require.Contains(t, r.Header.Get("Accept-Encoding"), "gzip")
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(gzEPG)
	})
	mux.HandleFunc("/guide.xml.gz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(gzEPG) })

	srv := httptest.NewServer(mux)
	defer srv.Close()

	for _, path := range []string{"/plain.xml", "/encoded.xml", "/guide.xml.gz"} {
		t.Run(path, func(t *testing.T) {
			store := NewStore()
			f := NewFetcher(quietLogger(), srv.URL+"/playlist.m3u", []string{srv.URL + path}, store)

			require.NoError(t, f.FetchAll(context.Background()))

			channels, ok := store.GetM3U()
			require.True(t, ok)
			require.Len(t, channels, 2)

			guide, channelMap, ok := store.GetEPG()
			require.True(t, ok)
			require.Equal(t, map[string]string{"espn.us": "US: ESPN", "cnn.us": "US: CNN"}, channelMap)
			require.Len(t, guide.Programs, 2)

			// Every playlist entry's tvg-id must exist in the guide.
			guideIDs := make(map[string]bool)
			for _, ch := range guide.Channels {
				guideIDs[ch.ID] = true
			}

			for id := range channelMap {
				require.True(t, guideIDs[id], id)
			}

			xmlData, ok := store.GetEPGXML()
			require.True(t, ok)
			require.Contains(t, string(xmlData), "<display-name>US: CNN</display-name>")
		})
	}
}

func TestFetchAll_FailureKeepsPreviousData(t *testing.T) {
	failEPG := false

	mux := http.NewServeMux()
	mux.HandleFunc("/playlist.m3u", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, testM3U) })
	mux.HandleFunc("/epg.xml", func(w http.ResponseWriter, _ *http.Request) {
		if failEPG {
			http.Error(w, "down", http.StatusBadGateway)

			return
		}

		_, _ = io.WriteString(w, testEPG)
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	store := NewStore()
	f := NewFetcher(quietLogger(), srv.URL+"/playlist.m3u", []string{srv.URL + "/epg.xml"}, store)
	require.NoError(t, f.FetchAll(context.Background()))

	before, _, _ := store.GetEPG()

	failEPG = true
	require.Error(t, f.FetchAll(context.Background()))

	after, _, ok := store.GetEPG()
	require.True(t, ok)
	require.Same(t, before, after, "a failed refresh must not replace the stored guide")
}

func TestFetch_ErrorsDoNotLeakCredentials(t *testing.T) {
	f := NewFetcher(quietLogger(), "http://127.0.0.1:1/get.php?username=me&password=hunter2", nil, NewStore())

	_, err := f.fetch(context.Background(), "http://127.0.0.1:1/get.php?username=me&password=hunter2")
	require.Error(t, err)
	require.False(t, strings.Contains(err.Error(), "hunter2"), err.Error())
}

func TestFetchAll_UnmatchedChannelsPointAtTheirPlaceholder(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/playlist.m3u", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, testM3UWithEvent) })
	mux.HandleFunc("/epg.xml", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, testEPG) })

	srv := httptest.NewServer(mux)
	defer srv.Close()

	store := NewStore()
	f := NewFetcher(quietLogger(), srv.URL+"/playlist.m3u", []string{srv.URL + "/epg.xml"}, store)
	require.NoError(t, f.FetchAll(context.Background()))

	guide, channelMap, ok := store.GetEPG()
	require.True(t, ok)
	require.Len(t, channelMap, 3, "placeholder included")

	var placeholderID string

	for id, name := range channelMap {
		if name == "WNBA 02: No Event Scheduled" {
			placeholderID = id
		}
	}

	require.NotEmpty(t, placeholderID)
	require.NotEqual(t, "wnba/event2", placeholderID)

	found := false

	for _, ch := range guide.Channels {
		if ch.ID == placeholderID {
			found = true
		}
	}

	require.True(t, found, "placeholder channel exists in the guide")
}

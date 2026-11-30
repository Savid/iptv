package data

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"sort"
	"strings"
	"time"

	"github.com/savid/iptv/internal/config"
	"github.com/savid/iptv/internal/epg"
	"github.com/savid/iptv/internal/m3u"
	"github.com/sirupsen/logrus"
)

// Log field names used more than once.
const (
	fieldChannels = "channels"
)

const (
	defaultTimeout = 5 * time.Minute
	maxBodySize    = 500 * 1024 * 1024 // 500MB for large EPG files
)

// Fetcher fetches M3U and EPG data from remote URLs.
type Fetcher struct {
	log        logrus.FieldLogger
	httpClient *http.Client
	m3uURL     string
	epgURLs    []string
	store      *Store
}

// NewFetcher creates a new data fetcher.
func NewFetcher(log logrus.FieldLogger, m3uURL string, epgURLs []string, store *Store) *Fetcher {
	return &Fetcher{
		log: log.WithField("component", "fetcher"),
		httpClient: &http.Client{
			Timeout: defaultTimeout,
		},
		m3uURL:  m3uURL,
		epgURLs: epgURLs,
		store:   store,
	}
}

// FetchAll fetches the playlist and every EPG source, builds the filtered
// guide and only then replaces the stored data, so a failure part-way through
// keeps serving the previous playlist and guide.
func (f *Fetcher) FetchAll(ctx context.Context) error {
	channels, err := f.fetchM3U(ctx)
	if err != nil {
		return fmt.Errorf("failed to fetch M3U: %w", err)
	}

	guide, channelMap, err := f.buildEPG(ctx, channels)
	if err != nil {
		return fmt.Errorf("failed to fetch EPG: %w", err)
	}

	if err := f.store.Update(channels, guide, channelMap); err != nil {
		return fmt.Errorf("failed to store data: %w", err)
	}

	return nil
}

// fetchM3U fetches and parses the M3U playlist.
func (f *Fetcher) fetchM3U(ctx context.Context) ([]m3u.Channel, error) {
	f.log.WithField("url", config.RedactURL(f.m3uURL)).Info("Fetching M3U playlist")

	data, err := f.fetch(ctx, f.m3uURL)
	if err != nil {
		return nil, err
	}

	channels, skipped, err := m3u.ParseLenient(data)
	if err != nil {
		return nil, fmt.Errorf("failed to parse M3U: %w", err)
	}

	if skipped > 0 {
		f.log.WithField("skipped", skipped).Warn("Skipped M3U entries without a stream URL")
	}

	if len(channels) == 0 {
		return nil, errors.New("M3U playlist has no channels")
	}

	f.log.WithField(fieldChannels, len(channels)).Info("M3U playlist loaded")
	f.logGroupSummary(channels)

	return channels, nil
}

// logGroupSummary logs a summary of channels per group, in a stable order.
func (f *Fetcher) logGroupSummary(channels []m3u.Channel) {
	groupCounts := make(map[string]int, 32)

	for _, ch := range channels {
		group := ch.Group
		if group == "" {
			group = "(no group)"
		}

		groupCounts[group]++
	}

	groups := make([]string, 0, len(groupCounts))
	for group := range groupCounts {
		groups = append(groups, group)
	}

	sort.Strings(groups)

	f.log.WithField("groups", len(groupCounts)).Info("Channel groups summary")

	for _, group := range groups {
		f.log.WithFields(logrus.Fields{
			"group":       group,
			fieldChannels: groupCounts[group],
		}).Debug("Group")
	}
}

// buildEPG fetches every EPG source, filters each against the playlist and
// merges them in priority order, adding placeholders for unmatched channels.
func (f *Fetcher) buildEPG(ctx context.Context, channels []m3u.Channel) (*epg.TV, map[string]string, error) {
	results := make([]*epg.FilterResult, 0, len(f.epgURLs))

	for i, epgURL := range f.epgURLs {
		log := f.log.WithFields(logrus.Fields{"url": config.RedactURL(epgURL), "priority": i + 1, "total": len(f.epgURLs)})
		log.Info("Fetching EPG source")

		body, gzipped, err := f.fetchRaw(ctx, epgURL)
		if err != nil {
			log.WithError(err).Warn("Failed to fetch EPG source")

			continue
		}

		result, err := epg.FilterSourceReader(f.log, opener(body, gzipped), channels)
		if err != nil {
			log.WithError(err).Warn("Failed to parse EPG source")

			continue
		}

		results = append(results, result)

		log.WithFields(logrus.Fields{
			fieldChannels: len(result.ChannelMap),
			"programmes":  len(result.EPG.Programs),
		}).Info("Filtered EPG source")
	}

	if len(results) == 0 {
		return nil, nil, errors.New("all EPG sources failed")
	}

	// Merge all results with program-level deduplication.
	merged := epg.MergeEPGs(results)

	guide, channelMap := epg.AddFakeChannels(f.log, &epg.TV{
		Channels: merged.Channels,
		Programs: merged.Programs,
	}, channels, merged.ChannelMap)

	f.log.WithFields(logrus.Fields{
		"sources":     len(results),
		fieldChannels: len(guide.Channels),
		"programmes":  len(guide.Programs),
	}).Info("Merged EPG data from all sources")

	return guide, channelMap, nil
}

// fetch downloads url and returns the decompressed body.
func (f *Fetcher) fetch(ctx context.Context, url string) ([]byte, error) {
	body, gzipped, err := f.fetchRaw(ctx, url)
	if err != nil {
		return nil, err
	}

	if !gzipped {
		return body, nil
	}

	r, err := gunzip(body)
	if err != nil {
		return nil, err
	}

	data, err := io.ReadAll(io.LimitReader(r, maxBodySize))
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}

	return data, nil
}

// opener returns a function yielding a fresh reader over the decompressed
// body each call, so a gzipped guide stays compressed in memory.
func opener(body []byte, gzipped bool) func() (io.Reader, error) {
	return func() (io.Reader, error) {
		if !gzipped {
			return bytes.NewReader(body), nil
		}

		r, err := gunzip(body)
		if err != nil {
			return nil, err
		}

		return io.LimitReader(r, maxBodySize), nil
	}
}

func gunzip(body []byte) (io.Reader, error) {
	r, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("failed to create gzip reader: %w", err)
	}

	return r, nil
}

// fetchRaw downloads url, returning the body as sent and whether it is gzipped.
func (f *Fetcher) fetchRaw(ctx context.Context, url string) ([]byte, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, false, fmt.Errorf("failed to create request: %w", err)
	}

	// Ask for gzip explicitly: Go then leaves the body compressed, which keeps
	// a large guide small in memory.
	req.Header.Set("Accept-Encoding", "gzip")

	resp, err := f.httpClient.Do(req)
	if err != nil {
		// *url.Error embeds the full URL (credentials included) in Error().
		var urlErr *neturl.Error
		if errors.As(err, &urlErr) {
			urlErr.URL = config.RedactURL(urlErr.URL)
		}

		return nil, false, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("unexpected status code: %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodySize))
	if err != nil {
		return nil, false, fmt.Errorf("failed to read response body: %w", err)
	}

	gzipped := strings.EqualFold(resp.Header.Get("Content-Encoding"), "gzip") ||
		(len(body) > 1 && body[0] == 0x1f && body[1] == 0x8b) // gzip served as a file

	f.log.WithFields(logrus.Fields{"size": len(body), "gzipped": gzipped}).Debug("Fetched data")

	return body, gzipped, nil
}

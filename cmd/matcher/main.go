// Package main provides a CLI tool for debugging EPG channel matching.
package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/savid/iptv/internal/epg"
	"github.com/savid/iptv/internal/m3u"
	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
)

const fetchTimeout = 5 * time.Minute

var (
	m3uPath       string
	epgPath       string
	logLevel      string
	unmatchedOnly bool
	log           = logrus.New()
)

func main() {
	rootCmd := &cobra.Command{
		Use:   "matcher",
		Short: "Debug EPG channel matching",
		Long: `A debugging tool to analyze how M3U channels match to EPG data.

It runs the same matching the server uses and reports, per M3U channel:
- how it matched (tvg-id, display-name, normalized) and to which EPG channel
- whether that EPG channel actually has programmes
- for unmatched channels, EPG channels with similar names

Examples:
  # Using local files
  go run ./cmd/matcher --m3u testdata/channels.m3u --epg testdata/epg.xml

  # Using URLs, only the channels that have no guide
  go run ./cmd/matcher --m3u https://example.com/playlist.m3u --epg https://epg.example.com/epg.xml --unmatched`,
		RunE: run,
	}

	rootCmd.Flags().StringVar(&m3uPath, "m3u", "", "Path or URL to M3U playlist (required)")
	rootCmd.Flags().StringVar(&epgPath, "epg", "", "Path or URL to EPG XML (required)")
	rootCmd.Flags().StringVar(&logLevel, "log-level", "warn", "Log level (debug, info, warn, error)")
	rootCmd.Flags().BoolVar(&unmatchedOnly, "unmatched", false, "Only list channels without guide data")

	for _, flag := range []string{"m3u", "epg"} {
		if err := rootCmd.MarkFlagRequired(flag); err != nil {
			log.WithError(err).Fatalf("Failed to mark %s flag as required", flag)
		}
	}

	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}

// loadData fetches data from a URL or reads from a local file.
func loadData(ctx context.Context, path string) ([]byte, error) {
	if !strings.HasPrefix(path, "http://") && !strings.HasPrefix(path, "https://") {
		return os.ReadFile(path)
	}

	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch URL: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP request failed with status: %s", resp.Status)
	}

	return io.ReadAll(resp.Body)
}

func run(cmd *cobra.Command, _ []string) error {
	level, err := logrus.ParseLevel(logLevel)
	if err != nil {
		return fmt.Errorf("invalid log level: %w", err)
	}

	log.SetLevel(level)

	m3uData, err := loadData(cmd.Context(), m3uPath)
	if err != nil {
		return fmt.Errorf("failed to load M3U: %w", err)
	}

	m3uChannels, skipped, err := m3u.ParseLenient(m3uData)
	if err != nil {
		return fmt.Errorf("failed to parse M3U: %w", err)
	}

	epgData, err := loadData(cmd.Context(), epgPath)
	if err != nil {
		return fmt.Errorf("failed to load EPG: %w", err)
	}

	epgTV, err := epg.Parse(epgData)
	if err != nil {
		return fmt.Errorf("failed to parse EPG: %w", err)
	}

	result := epg.FilterForMerge(log, epgTV, m3uChannels)

	report(m3uChannels, skipped, epgTV, result.Matches)

	return nil
}

func report(m3uChannels []m3u.Channel, skipped int, epgTV *epg.TV, matches []epg.ChannelMatch) {
	byName := make(map[string]epg.ChannelMatch, len(matches))
	for _, m := range matches {
		byName[m.M3UName] = m
	}

	var (
		withGuide, noProgrammes []epg.ChannelMatch
		unmatched               []m3u.Channel
		byMethod                = map[string]int{}
		seen                    = map[string]bool{}
	)

	for _, ch := range m3uChannels {
		if ch.Name == "" || seen[ch.Name] {
			continue
		}

		seen[ch.Name] = true

		m, ok := byName[ch.Name]

		switch {
		case !ok:
			unmatched = append(unmatched, ch)
		case m.Programmes == 0:
			noProgrammes = append(noProgrammes, m)
		default:
			withGuide = append(withGuide, m)
			byMethod[m.Method]++
		}
	}

	rule := strings.Repeat("=", 100)

	if !unmatchedOnly {
		fmt.Println(rule)
		fmt.Printf("WITH GUIDE (%d)\n", len(withGuide))
		fmt.Println(rule)

		for _, m := range withGuide {
			printMatch(epgTV, m)
		}

		fmt.Println()
	}

	fmt.Println(rule)
	fmt.Printf("MATCHED, BUT THE EPG CHANNEL HAS NO PROGRAMMES (%d)\n", len(noProgrammes))
	fmt.Println(rule)

	for _, m := range noProgrammes {
		printMatch(epgTV, m)
	}

	fmt.Println()
	fmt.Println(rule)
	fmt.Printf("NO EPG MATCH (%d)\n", len(unmatched))
	fmt.Println(rule)

	for _, ch := range unmatched {
		fmt.Printf("  %-45s tvg-id=%q group=%q\n", truncate(ch.Name, 45), ch.TVGID, ch.Group)

		for _, suggestion := range closestNames(ch.Name, epgTV.Channels) {
			fmt.Printf("      ? %s\n", suggestion)
		}
	}

	total := len(seen)

	fmt.Println()
	fmt.Println(rule)
	fmt.Println("SUMMARY")
	fmt.Println(rule)
	fmt.Printf("  M3U channels:            %d (skipped entries without URL: %d)\n", total, skipped)
	fmt.Printf("  EPG channels:            %d, programmes: %d\n", len(epgTV.Channels), len(epgTV.Programs))
	fmt.Printf("  With guide:              %d (%.1f%%)\n", len(withGuide), percent(len(withGuide), total))
	fmt.Printf("    by tvg-id:             %d\n", byMethod[epg.MatchByTVGID])
	fmt.Printf("    by display-name:       %d\n", byMethod[epg.MatchByName])
	fmt.Printf("    by normalized name:    %d\n", byMethod[epg.MatchByNormalized])
	fmt.Printf("    by alias:              %d\n", byMethod[epg.MatchByAlias])
	fmt.Printf("    by normalized alias:   %d\n", byMethod[epg.MatchByNormalizedAlias])
	fmt.Printf("    cross-region:          %d\n", byMethod[epg.MatchCrossRegion])
	fmt.Printf("  Matched, no programmes:  %d\n", len(noProgrammes))
	fmt.Printf("  No EPG match:            %d\n", len(unmatched))
	fmt.Println(rule)
}

func printMatch(epgTV *epg.TV, m epg.ChannelMatch) {
	src := epgTV.Channels[m.EPGIndex]
	fmt.Printf("  %-45s -> %-35s %-28s [%-12s %4d programmes]\n",
		truncate(m.M3UName, 45), truncate(src.DisplayName, 35), truncate(m.SourceID, 28), m.Method, m.Programmes)
}

func percent(n, total int) float64 {
	if total == 0 {
		return 0
	}

	return 100 * float64(n) / float64(total)
}

// closestNames suggests up to 5 EPG display names sharing the most words with name.
func closestNames(name string, channels []epg.Channel) []string {
	tokens := strings.Fields(strings.ToLower(name))
	if len(tokens) == 0 {
		return nil
	}

	type scored struct {
		name  string
		score int
	}

	candidates := make([]scored, 0, 16)

	for _, ch := range channels {
		for _, candidate := range ch.Names() {
			words := make(map[string]bool)
			for _, w := range strings.Fields(strings.ToLower(candidate)) {
				words[w] = true
			}

			score := 0

			for _, token := range tokens {
				if words[token] {
					score++
				}
			}

			if score > 0 {
				candidates = append(candidates, scored{name: fmt.Sprintf("%s [%s]", candidate, ch.ID), score: score})
			}
		}
	}

	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].score > candidates[j].score })

	result := make([]string, 0, 5)
	for i := 0; i < len(candidates) && len(result) < 5; i++ {
		result = append(result, candidates[i].name)
	}

	return result
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}

	return s[:maxLen-3] + "..."
}

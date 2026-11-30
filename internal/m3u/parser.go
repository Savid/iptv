// Package m3u provides parsing and rewriting functionality for M3U playlist files.
package m3u

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var (
	// ErrIncompleteChannel is returned when an #EXTINF line has no corresponding URL.
	ErrIncompleteChannel = errors.New("found #EXTINF without URL at end of file")
	// ErrOrphanedChannel is returned when a new #EXTINF is found before the previous one has a URL.
	ErrOrphanedChannel = errors.New("found #EXTINF without URL for previous channel")
)

// Channel represents a single channel entry in an M3U playlist.
type Channel struct {
	Name     string
	URL      string
	TVGID    string
	TVGName  string
	TVGLogo  string
	Group    string
	Original string
}

// Parse extracts channel information from M3U playlist data. It is strict: an
// #EXTINF without a URL fails the whole playlist. See ParseLenient.
func Parse(data []byte) ([]Channel, error) {
	channels, skipped, err := parse(data)
	if err != nil {
		return nil, err
	}

	if len(skipped) > 0 {
		return nil, skipped[0]
	}

	return channels, nil
}

// ParseLenient is Parse, but an #EXTINF without a URL is skipped instead of
// failing the playlist. It returns how many entries were skipped, so one bad
// line from a provider doesn't take every channel offline.
func ParseLenient(data []byte) ([]Channel, int, error) {
	channels, skipped, err := parse(data)

	return channels, len(skipped), err
}

func parse(data []byte) ([]Channel, []error, error) {
	channels := make([]Channel, 0, 100)
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024) // allow long #EXTINF lines

	var (
		current *Channel
		skipped []error
	)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())

		switch {
		case line == "", strings.HasPrefix(line, "#EXTM3U"):
			continue
		case strings.HasPrefix(line, "#EXTINF:"):
			if current != nil {
				skipped = append(skipped, ErrOrphanedChannel)
			}

			current = parseExtinf(line)
		case strings.HasPrefix(line, "#"):
			continue // other directives (#EXTVLCOPT, #EXTGRP, ...)
		case current != nil:
			current.URL = line
			channels = append(channels, *current)
			current = nil
		}
	}

	if err := scanner.Err(); err != nil {
		return nil, nil, fmt.Errorf("error scanning M3U data: %w", err)
	}

	if current != nil {
		skipped = append(skipped, ErrIncompleteChannel)
	}

	return channels, skipped, nil
}

func parseExtinf(line string) *Channel {
	ch := &Channel{
		Original: line,
		TVGID:    extractAttribute(line, "tvg-id"),
		TVGName:  extractAttribute(line, "tvg-name"),
		TVGLogo:  extractAttribute(line, "tvg-logo"),
		Group:    extractAttribute(line, "group-title"),
	}

	if parts := strings.SplitN(line, ",", 2); len(parts) == 2 {
		ch.Name = strings.TrimSpace(parts[1])
	}

	return ch
}

var attributeRes = map[string]*regexp.Regexp{}

func init() {
	for _, attr := range []string{"tvg-id", "tvg-name", "tvg-logo", "group-title"} {
		attributeRes[attr] = regexp.MustCompile(regexp.QuoteMeta(attr) + `="([^"]*)"`)
	}
}

func extractAttribute(line, attr string) string {
	re, ok := attributeRes[attr]
	if !ok {
		re = regexp.MustCompile(regexp.QuoteMeta(attr) + `="([^"]*)"`)
	}

	if matches := re.FindStringSubmatch(line); len(matches) > 1 {
		return matches[1]
	}

	return ""
}

// Rewrite generates an M3U playlist with upstream URLs.
// If channelMap is provided (EPG channel ID → M3U name), it sets tvg-id from matched EPG IDs.
func Rewrite(channels []Channel, channelMap map[string]string) string {
	// Build reverse map: M3U name → EPG channel ID (use first match).
	// Keep the full EPG ID (including any suffix) so Plex can match correctly.
	nameToEPGID := make(map[string]string, len(channelMap))

	for epgID, m3uName := range channelMap {
		if _, exists := nameToEPGID[m3uName]; !exists {
			nameToEPGID[m3uName] = epgID
		}
	}

	var sb strings.Builder

	sb.WriteString("#EXTM3U\n")

	for i, channel := range channels {
		// Use matched EPG channel ID if available, otherwise keep original tvg-id.
		tvgID := channel.TVGID
		if epgID, ok := nameToEPGID[channel.Name]; ok {
			tvgID = epgID
		}

		fmt.Fprintf(&sb, "#EXTINF:-1 tvg-id=\"%s\" tvg-name=\"%s\" tvg-logo=\"%s\" group-title=\"%s\",%s\n",
			tvgID,
			channel.TVGName,
			channel.TVGLogo,
			channel.Group,
			channel.Name,
		)
		sb.WriteString(channel.URL + "\n")

		if i < len(channels)-1 {
			sb.WriteString("\n")
		}
	}

	return sb.String()
}

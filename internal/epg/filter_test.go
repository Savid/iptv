package epg

import (
	"io"
	"testing"

	"github.com/savid/iptv/internal/m3u"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

func newTestLogger() logrus.FieldLogger {
	logger := logrus.New()
	logger.SetOutput(io.Discard)

	return logger
}

func TestFilter_MatchingChannels(t *testing.T) {
	log := newTestLogger()

	epgData := &TV{
		Channels: []Channel{
			{ID: "espn.us", DisplayName: "ESPN", Icon: Icon{Src: "http://logo.example.com/espn.png"}},
			{ID: "hbo.us", DisplayName: "HBO", Icon: Icon{Src: "http://logo.example.com/hbo.png"}},
			{ID: "cnn.us", DisplayName: "CNN", Icon: Icon{Src: "http://logo.example.com/cnn.png"}},
		},
		Programs: []Programme{
			{Channel: "espn.us", Start: "20260104120000 +0000", Stop: "20260104130000 +0000", Title: "SportsCenter"},
			{Channel: "hbo.us", Start: "20260104120000 +0000", Stop: "20260104140000 +0000", Title: "Movie"},
			{Channel: "cnn.us", Start: "20260104120000 +0000", Stop: "20260104130000 +0000", Title: "News"},
		},
	}

	m3uChannels := []m3u.Channel{
		{Name: "ESPN", URL: "http://stream.example.com/1"},
		{Name: "HBO", URL: "http://stream.example.com/2"},
	}

	filtered, channelMap := Filter(log, epgData, m3uChannels)

	require.Len(t, filtered.Channels, 2)
	require.Len(t, filtered.Programs, 2)

	require.Equal(t, "ESPN", channelMap["espn.us"])
	require.Equal(t, "HBO", channelMap["hbo.us"])

	_, hasCNN := channelMap["cnn.us"]

	require.False(t, hasCNN)
}

func TestFilter_NoMatchingChannels(t *testing.T) {
	log := newTestLogger()

	epgData := &TV{
		Channels: []Channel{
			{ID: "unknown.channel", DisplayName: "Unknown Channel"},
		},
		Programs: []Programme{
			{Channel: "unknown.channel", Start: "20260104120000 +0000", Stop: "20260104130000 +0000", Title: "Show"},
		},
	}

	m3uChannels := []m3u.Channel{
		{Name: "ESPN", URL: "http://stream.example.com/1", TVGLogo: "http://logo.example.com/espn.png"},
		{Name: "HBO", URL: "http://stream.example.com/2", TVGLogo: "http://logo.example.com/hbo.png"},
	}

	filtered, channelMap := Filter(log, epgData, m3uChannels)

	require.Len(t, filtered.Channels, 2)
	require.Len(t, filtered.Programs, 2)

	for _, ch := range filtered.Channels {
		require.Contains(t, []string{"ESPN", "HBO"}, ch.DisplayName)
	}

	require.Len(t, channelMap, 2)
}

func TestFilter_PartialMatch(t *testing.T) {
	log := newTestLogger()

	epgData := &TV{
		Channels: []Channel{
			{ID: "espn.us", DisplayName: "ESPN"},
		},
		Programs: []Programme{
			{Channel: "espn.us", Start: "20260104120000 +0000", Stop: "20260104130000 +0000", Title: "SportsCenter"},
		},
	}

	m3uChannels := []m3u.Channel{
		{Name: "ESPN", URL: "http://stream.example.com/1"},
		{Name: "HBO", URL: "http://stream.example.com/2", TVGLogo: "http://logo.example.com/hbo.png"},
	}

	filtered, channelMap := Filter(log, epgData, m3uChannels)

	require.Len(t, filtered.Channels, 2)
	require.Len(t, filtered.Programs, 2)

	hasESPN := false
	hasHBO := false

	for _, ch := range filtered.Channels {
		if ch.DisplayName == "ESPN" {
			hasESPN = true

			require.Equal(t, "espn.us", ch.ID)
		}

		if ch.DisplayName == "HBO" {
			hasHBO = true
		}
	}

	require.True(t, hasESPN)
	require.True(t, hasHBO)

	require.Len(t, channelMap, 2)
}

func TestFilter_DuplicateEPGChannels(t *testing.T) {
	log := newTestLogger()

	epgData := &TV{
		Channels: []Channel{
			{ID: "espn.1", DisplayName: "ESPN"},
			{ID: "espn.2", DisplayName: "ESPN"},
		},
		Programs: []Programme{
			{Channel: "espn.1", Start: "20260104120000 +0000", Stop: "20260104130000 +0000", Title: "Show 1"},
			{Channel: "espn.2", Start: "20260104120000 +0000", Stop: "20260104130000 +0000", Title: "Show 2"},
		},
	}

	m3uChannels := []m3u.Channel{
		{Name: "ESPN", URL: "http://stream.example.com/1"},
	}

	filtered, channelMap := Filter(log, epgData, m3uChannels)

	require.Len(t, filtered.Channels, 1)
	require.Equal(t, "ESPN", filtered.Channels[0].DisplayName)
	require.Len(t, channelMap, 1)
}

func TestFilter_DuplicateChannelIDs(t *testing.T) {
	log := newTestLogger()

	epgData := &TV{
		Channels: []Channel{
			{ID: "same.id", DisplayName: "Channel A"},
			{ID: "same.id", DisplayName: "Channel B"},
		},
		Programs: []Programme{
			{Channel: "same.id", Start: "20260104120000 +0000", Stop: "20260104130000 +0000", Title: "Show"},
		},
	}

	m3uChannels := []m3u.Channel{
		{Name: "Channel A", URL: "http://stream.example.com/a"},
		{Name: "Channel B", URL: "http://stream.example.com/b"},
	}

	filtered, channelMap := Filter(log, epgData, m3uChannels)

	require.Len(t, filtered.Channels, 2)

	ids := make([]string, 0, len(filtered.Channels))

	for _, ch := range filtered.Channels {
		ids = append(ids, ch.ID)
	}

	require.Contains(t, ids, "same.id")
	require.Contains(t, ids, "same.id-2")

	require.Len(t, channelMap, 2)
}

func TestFilter_EmptyChannelID(t *testing.T) {
	log := newTestLogger()

	epgData := &TV{
		Channels: []Channel{
			{ID: "", DisplayName: "ESPN"},
		},
		Programs: []Programme{},
	}

	m3uChannels := []m3u.Channel{
		{Name: "ESPN", URL: "http://stream.example.com/1"},
	}

	filtered, channelMap := Filter(log, epgData, m3uChannels)

	require.Len(t, filtered.Channels, 1)
	require.NotEmpty(t, filtered.Channels[0].ID)
	require.Len(t, channelMap, 1)
}

func TestFilter_ProgrammeFiltering(t *testing.T) {
	log := newTestLogger()

	epgData := &TV{
		Channels: []Channel{
			{ID: "espn.us", DisplayName: "ESPN"},
			{ID: "cnn.us", DisplayName: "CNN"},
		},
		Programs: []Programme{
			{Channel: "espn.us", Start: "20260104120000 +0000", Stop: "20260104130000 +0000", Title: "ESPN Show"},
			{Channel: "cnn.us", Start: "20260104120000 +0000", Stop: "20260104130000 +0000", Title: "CNN Show"},
			{Channel: "unknown", Start: "20260104120000 +0000", Stop: "20260104130000 +0000", Title: "Unknown Show"},
		},
	}

	m3uChannels := []m3u.Channel{
		{Name: "ESPN", URL: "http://stream.example.com/1"},
	}

	filtered, _ := Filter(log, epgData, m3uChannels)

	espnPrograms := 0

	for _, prog := range filtered.Programs {
		if prog.Title == "ESPN Show" {
			espnPrograms++
		}

		require.NotEqual(t, "Unknown Show", prog.Title)
		require.NotEqual(t, "CNN Show", prog.Title)
	}

	require.Equal(t, 1, espnPrograms)
}

func TestFilter_ProgrammeDuplication(t *testing.T) {
	log := newTestLogger()

	epgData := &TV{
		Channels: []Channel{
			{ID: "same.id", DisplayName: "Channel A"},
			{ID: "same.id", DisplayName: "Channel B"},
		},
		Programs: []Programme{
			{Channel: "same.id", Start: "20260104120000 +0000", Stop: "20260104130000 +0000", Title: "Shared Show"},
		},
	}

	m3uChannels := []m3u.Channel{
		{Name: "Channel A", URL: "http://stream.example.com/a"},
		{Name: "Channel B", URL: "http://stream.example.com/b"},
	}

	filtered, _ := Filter(log, epgData, m3uChannels)

	sharedShowCount := 0

	for _, prog := range filtered.Programs {
		if prog.Title == "Shared Show" {
			sharedShowCount++
		}
	}

	require.Equal(t, 2, sharedShowCount)
}

func TestFilter_GenerateFakeChannels(t *testing.T) {
	log := newTestLogger()

	epgData := &TV{
		Channels: []Channel{},
		Programs: []Programme{},
	}

	m3uChannels := []m3u.Channel{
		{Name: "New Channel", URL: "http://stream.example.com/1", TVGLogo: "http://logo.example.com/new.png"},
	}

	filtered, channelMap := Filter(log, epgData, m3uChannels)

	require.Len(t, filtered.Channels, 1)
	require.Equal(t, "New Channel", filtered.Channels[0].DisplayName)
	require.Equal(t, "http://logo.example.com/new.png", filtered.Channels[0].Icon.Src)
	require.NotEmpty(t, filtered.Channels[0].ID)

	require.Len(t, channelMap, 1)
}

func TestFilter_GenerateFakeProgrammes(t *testing.T) {
	log := newTestLogger()

	epgData := &TV{
		Channels: []Channel{
			{ID: "espn.us", DisplayName: "ESPN"},
		},
		Programs: []Programme{},
	}

	m3uChannels := []m3u.Channel{
		{Name: "ESPN", URL: "http://stream.example.com/1"},
	}

	filtered, _ := Filter(log, epgData, m3uChannels)

	require.Len(t, filtered.Programs, 1)
	require.Equal(t, "ESPN", filtered.Programs[0].Title)
	require.Equal(t, "No programme information available", filtered.Programs[0].Description)
}

func TestFilter_EmptyM3UChannels(t *testing.T) {
	log := newTestLogger()

	epgData := &TV{
		Channels: []Channel{
			{ID: "espn.us", DisplayName: "ESPN"},
		},
		Programs: []Programme{
			{Channel: "espn.us", Start: "20260104120000 +0000", Stop: "20260104130000 +0000", Title: "Show"},
		},
	}

	m3uChannels := []m3u.Channel{}

	filtered, channelMap := Filter(log, epgData, m3uChannels)

	require.Empty(t, filtered.Channels)
	require.Empty(t, filtered.Programs)
	require.Empty(t, channelMap)
}

func TestFilter_EmptyChannelNames(t *testing.T) {
	log := newTestLogger()

	epgData := &TV{
		Channels: []Channel{},
		Programs: []Programme{},
	}

	m3uChannels := []m3u.Channel{
		{Name: "", URL: "http://stream.example.com/1"},
		{Name: "Valid", URL: "http://stream.example.com/2"},
	}

	filtered, channelMap := Filter(log, epgData, m3uChannels)

	require.Len(t, filtered.Channels, 1)
	require.Equal(t, "Valid", filtered.Channels[0].DisplayName)
	require.Len(t, channelMap, 1)
}

func TestGenerateChannelID(t *testing.T) {
	tests := []struct {
		name        string
		displayName string
	}{
		{name: "simple name", displayName: "ESPN"},
		{name: "name with spaces", displayName: "FOX Sports 1"},
		{name: "unicode name", displayName: "Télé Zürich"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id := generateChannelID(tt.displayName)
			require.NotEmpty(t, id)
			require.Len(t, id, 32)

			id2 := generateChannelID(tt.displayName)
			require.Equal(t, id, id2)
		})
	}

	id1 := generateChannelID("ESPN")
	id2 := generateChannelID("HBO")

	require.NotEqual(t, id1, id2)
}

func TestFilter_CategoryPopulation(t *testing.T) {
	log := newTestLogger()

	epgData := &TV{
		Channels: []Channel{
			{ID: "espn.us", DisplayName: "ESPN"},
			{ID: "hbo.us", DisplayName: "HBO"},
		},
		Programs: []Programme{
			{Channel: "espn.us", Start: "20260104120000 +0000", Stop: "20260104130000 +0000", Title: "SportsCenter"},
			{Channel: "hbo.us", Start: "20260104120000 +0000", Stop: "20260104140000 +0000", Title: "Movie"},
		},
	}

	m3uChannels := []m3u.Channel{
		{Name: "ESPN", URL: "http://stream.example.com/1", Group: "US Sports"},
		{Name: "HBO", URL: "http://stream.example.com/2", Group: "US Movies"},
	}

	filtered, _ := Filter(log, epgData, m3uChannels)

	require.Len(t, filtered.Programs, 2)

	categoryMap := make(map[string]string)

	for _, prog := range filtered.Programs {
		categoryMap[prog.Title] = firstCategory(prog)
	}

	require.Equal(t, "US Sports", categoryMap["SportsCenter"])
	require.Equal(t, "US Movies", categoryMap["Movie"])
}

func TestFilter_CategoryPopulationForFakeChannels(t *testing.T) {
	log := newTestLogger()

	epgData := &TV{
		Channels: []Channel{},
		Programs: []Programme{},
	}

	m3uChannels := []m3u.Channel{
		{Name: "New Sports Channel", URL: "http://stream.example.com/1", Group: "Sports"},
		{Name: "New Movie Channel", URL: "http://stream.example.com/2", Group: "Movies"},
	}

	filtered, _ := Filter(log, epgData, m3uChannels)

	require.Len(t, filtered.Programs, 2)

	categoryMap := make(map[string]string)

	for _, prog := range filtered.Programs {
		categoryMap[prog.Title] = firstCategory(prog)
	}

	require.Equal(t, "Sports", categoryMap["New Sports Channel"])
	require.Equal(t, "Movies", categoryMap["New Movie Channel"])
}

func TestFilter_CategoryPopulationForFakeProgrammes(t *testing.T) {
	log := newTestLogger()

	epgData := &TV{
		Channels: []Channel{
			{ID: "espn.us", DisplayName: "ESPN"},
		},
		Programs: []Programme{},
	}

	m3uChannels := []m3u.Channel{
		{Name: "ESPN", URL: "http://stream.example.com/1", Group: "US Sports"},
	}

	filtered, _ := Filter(log, epgData, m3uChannels)

	require.Len(t, filtered.Programs, 1)
	require.Equal(t, "ESPN", filtered.Programs[0].Title)
	require.Equal(t, []string{"US Sports"}, filtered.Programs[0].Categories)
}

func TestBuildCategoryMap(t *testing.T) {
	tests := []struct {
		name     string
		channels []m3u.Channel
		expected map[string]string
	}{
		{
			name:     "empty channels",
			channels: []m3u.Channel{},
			expected: map[string]string{},
		},
		{
			name: "channels with groups",
			channels: []m3u.Channel{
				{Name: "ESPN", Group: "Sports"},
				{Name: "HBO", Group: "Movies"},
			},
			expected: map[string]string{"ESPN": "Sports", "HBO": "Movies"},
		},
		{
			name: "channels without groups",
			channels: []m3u.Channel{
				{Name: "ESPN", Group: "Sports"},
				{Name: "HBO", Group: ""},
			},
			expected: map[string]string{"ESPN": "Sports"},
		},
		{
			name: "empty names ignored",
			channels: []m3u.Channel{
				{Name: "", Group: "Sports"},
				{Name: "HBO", Group: "Movies"},
			},
			expected: map[string]string{"HBO": "Movies"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := buildCategoryMap(tt.channels)
			require.Equal(t, tt.expected, result)
		})
	}
}

func TestNormalizeChannelName(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "simple name",
			input:    "ESPN",
			expected: "espn",
		},
		{
			name:     "US prefix with colon",
			input:    "US: ESPN",
			expected: "espn",
		},
		{
			name:     "USA prefix with spaces",
			input:    "USA  ESPN",
			expected: "espn",
		},
		{
			name:     "AU prefix",
			input:    "AU: Fox Sports 501",
			expected: "fox sports 501",
		},
		{
			name:     "quality suffix HD",
			input:    "ESPN (HD)",
			expected: "espn",
		},
		{
			name:     "multiple suffixes",
			input:    "US ESPN 1 (HD) (S)",
			expected: "espn 1",
		},
		{
			name:     "Carib prefix",
			input:    "Carib ESPN (D)",
			expected: "espn",
		},
		{
			name:     "normalize whitespace",
			input:    "FOX   NEWS  ",
			expected: "fox news",
		},
		{
			name:     "EMEA suffix",
			input:    "PH TFC (EMEA)",
			expected: "tfc",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := normalizeChannelName(tt.input)
			require.Equal(t, tt.expected, result)
		})
	}
}

func firstCategory(prog Programme) string {
	if len(prog.Categories) == 0 {
		return ""
	}

	return prog.Categories[0]
}

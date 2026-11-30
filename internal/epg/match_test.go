package epg

import (
	"strings"
	"testing"

	"github.com/savid/iptv/internal/m3u"
	"github.com/stretchr/testify/require"
)

func prog(channel, start, title string) Programme {
	return Programme{Channel: channel, Start: start, Stop: start, Title: title}
}

// matchesByName runs the matcher and indexes the result by M3U name.
func matchesByName(t *testing.T, epgData *TV, channels []m3u.Channel) map[string]ChannelMatch {
	t.Helper()

	out := make(map[string]ChannelMatch)
	for _, m := range matchChannels(newTestLogger(), epgData.Channels, countProgrammes(epgData.Programs), channels) {
		out[m.M3UName] = m
	}

	return out
}

func TestMatch_UsesAliasesWhenPrimaryNamesFail(t *testing.T) {
	// The only usable name is an alias, and not the last <display-name>.
	epgData := &TV{
		Channels: []Channel{{
			ID:          "racing.au",
			DisplayName: "R.COM",
			Aliases:     []string{"AU: Racing Channel One", "AU (KAYO) Racing extra"},
		}},
		Programs: []Programme{prog("racing.au", "1", "Races")},
	}

	got := matchesByName(t, epgData, []m3u.Channel{{Name: "AU: Racing Channel One", Group: "Australia"}})

	require.Equal(t, "racing.au", got["AU: Racing Channel One"].SourceID)
	require.Equal(t, MatchByAlias, got["AU: Racing Channel One"].Method)
}

func TestMatch_PrimaryNameBeatsAnotherChannelsAlias(t *testing.T) {
	// Real shape: an aggregator put "USA TLC CHANNEL" on CMC's aliases.
	epgData := &TV{
		Channels: []Channel{
			{ID: "cmcchannel.us", DisplayName: "CMC CHANNEL", Aliases: []string{"USA TLC CHANNEL"}},
			{ID: "tlc.us", DisplayName: "TLC", Aliases: []string{"TLC HD"}},
		},
		Programs: []Programme{prog("cmcchannel.us", "1", "c"), prog("tlc.us", "1", "t")},
	}

	got := matchesByName(t, epgData, []m3u.Channel{{Name: "USA  TLC CHANNEL", Group: "United States"}})

	require.Equal(t, "tlc.us", got["USA  TLC CHANNEL"].SourceID)
	require.Equal(t, MatchByNormalized, got["USA  TLC CHANNEL"].Method)
}

func TestMatch_DeadTVGIDFallsBackToName(t *testing.T) {
	epgData := &TV{
		Channels: []Channel{{ID: "cnn.us", DisplayName: "CNN"}},
		Programs: []Programme{prog("cnn.us", "1", "News")},
	}

	got := matchesByName(t, epgData, []m3u.Channel{{Name: "US: CNN", TVGID: "8249", Group: "US News"}})

	require.Equal(t, "cnn.us", got["US: CNN"].SourceID)
	require.Equal(t, MatchByNormalized, got["US: CNN"].Method)
}

func TestMatch_TVGIDWithoutProgrammesPrefersNameWithProgrammes(t *testing.T) {
	epgData := &TV{
		Channels: []Channel{
			{ID: "espn.dead", DisplayName: "ESPN old"},
			{ID: "espn.us", DisplayName: "ESPN"},
		},
		Programs: []Programme{prog("espn.us", "1", "SportsCenter")},
	}

	got := matchesByName(t, epgData, []m3u.Channel{{Name: "US: ESPN", TVGID: "espn.dead"}})

	require.Equal(t, "espn.us", got["US: ESPN"].SourceID)
}

func TestMatch_TVGIDWithoutProgrammesKeptWhenNothingBetter(t *testing.T) {
	epgData := &TV{Channels: []Channel{{ID: "quiet.us", DisplayName: "Quiet"}}}

	got := matchesByName(t, epgData, []m3u.Channel{{Name: "US: Something", TVGID: "quiet.us"}})

	require.Equal(t, "quiet.us", got["US: Something"].SourceID)
	require.Equal(t, MatchByTVGID, got["US: Something"].Method)
}

func TestMatch_SeveralFeedsShareOneGuideChannel(t *testing.T) {
	epgData := &TV{
		Channels: []Channel{{ID: "espn.us", DisplayName: "ESPN"}},
		Programs: []Programme{prog("espn.us", "1", "SportsCenter"), prog("espn.us", "2", "NFL Live")},
	}

	channels := []m3u.Channel{
		{Name: "US: ESPN", Group: "US Sports"},
		{Name: "US ESPN (S)", Group: "US Sports"},
		{Name: "USA  ESPN FHD", Group: "United States"},
	}

	filtered := FilterForMerge(newTestLogger(), epgData, channels)

	require.Len(t, filtered.Matches, 3)

	ids := make(map[string]bool)
	for _, m := range filtered.Matches {
		require.Equal(t, "espn.us", m.SourceID)
		ids[m.OutputID] = true
	}

	require.Equal(t, map[string]bool{"espn.us": true, "espn.us-2": true, "espn.us-3": true}, ids)
	require.Len(t, filtered.EPG.Programs, 6, "every feed gets its own copy of the guide")

	for id := range ids {
		require.Contains(t, filtered.ChannelMap, id)
	}
}

func TestMatch_SuffixSkipsRealIDs(t *testing.T) {
	epgData := &TV{
		Channels: []Channel{
			{ID: "espn.us", DisplayName: "ESPN"},
			{ID: "espn.us-2", DisplayName: "Something Else"},
		},
	}

	got := matchesByName(t, epgData, []m3u.Channel{{Name: "US: ESPN"}, {Name: "USA  ESPN"}})

	require.Equal(t, "espn.us", got["US: ESPN"].OutputID)
	require.Equal(t, "espn.us-3", got["USA  ESPN"].OutputID)
}

func TestMatch_RegionMismatchIsRejected(t *testing.T) {
	epgData := &TV{
		Channels: []Channel{{ID: "abc.au", DisplayName: "ABC"}},
		Programs: []Programme{prog("abc.au", "1", "Australian news")},
	}

	got := matchesByName(t, epgData, []m3u.Channel{
		{Name: "USA  ABC", Group: "United States"},
		{Name: "AU: ABC", Group: "Australia"},
	})

	require.NotContains(t, got, "USA  ABC", "US ABC must not get Australia's ABC guide")
	require.Equal(t, "abc.au", got["AU: ABC"].SourceID)
}

func TestMatch_RegionFromGroupPicksTheRightCountry(t *testing.T) {
	epgData := &TV{
		Channels: []Channel{
			{ID: "espn1.us", DisplayName: "ESPN 1"},
			{ID: "espn1.au", DisplayName: "ESPN 1"},
		},
		Programs: []Programme{prog("espn1.us", "1", "US"), prog("espn1.us", "2", "US"), prog("espn1.au", "1", "AU")},
	}

	got := matchesByName(t, epgData, []m3u.Channel{{Name: "ESPN 1 FHD", Group: "Australia Sports"}})

	require.Equal(t, "espn1.au", got["ESPN 1 FHD"].SourceID)
}

func TestMatch_PrefersEastFeedUnlessWestAskedFor(t *testing.T) {
	epgData := &TV{
		Channels: []Channel{
			{ID: "paramount.west.us", DisplayName: "Paramount Network (West)"},
			{ID: "paramount.us", DisplayName: "Paramount Network (East)"},
		},
		Programs: []Programme{
			prog("paramount.west.us", "1", "w"), prog("paramount.west.us", "2", "w"),
			prog("paramount.us", "1", "e"),
		},
	}

	got := matchesByName(t, epgData, []m3u.Channel{
		{Name: "US: Paramount Network"},
		{Name: "US: Paramount Network West"},
	})

	require.Equal(t, "paramount.us", got["US: Paramount Network"].SourceID)
	require.Equal(t, "paramount.west.us", got["US: Paramount Network West"].SourceID)
}

func TestMatch_PrefersCandidateWithProgrammes(t *testing.T) {
	epgData := &TV{
		Channels: []Channel{
			{ID: "cnn.empty.us", DisplayName: "CNN"},
			{ID: "cnn.us", DisplayName: "CNN"},
		},
		Programs: []Programme{prog("cnn.us", "1", "News")},
	}

	got := matchesByName(t, epgData, []m3u.Channel{{Name: "US: CNN"}})

	require.Equal(t, "cnn.us", got["US: CNN"].SourceID)
}

func TestMatch_UnrelatedNamesStayUnmatched(t *testing.T) {
	epgData := &TV{
		Channels: []Channel{{ID: "tntsports.uk", DisplayName: "TNT Sports | Event 1"}},
		Programs: []Programme{prog("tntsports.uk", "1", "x")},
	}

	got := matchesByName(t, epgData, []m3u.Channel{{Name: "Stan Sport AU Event 1", Group: "Stan Sport"}})

	require.Empty(t, got)
}

func TestNormalizeChannelName_ProviderVariants(t *testing.T) {
	tests := map[string]string{
		"UKHD Sky Sports+ HD":                 "sky sports+",
		"UK FHD  Sky Sports+ FHD":             "sky sports+",
		"AU (KAYO) FOX SPORTS 502 (D)":        "fox sports 502",
		"FHD SKY SPORTS NZ 1":                 "sky sports nz 1",
		"USA  FXX":                            "fxx",
		"FXX EAST":                            "fxx",
		"US: A&E":                             "a&e",
		"ESPN2":                               "espn 2",
		"(AU) (7Plus) (BNE) 7two":             "7 two",
		"AU (9Now) 9Go! (QLD)":                "9 go",
		"AU (9Now) Channel 9 (QLD)":           "channel 9",
		"USA  TLC CHANNEL":                    "tlc",
		"USA  USA NETWORK":                    "usa network",
		"USA Network":                         "usa network",
		"AU: Racing.com":                      "racingcom",
		"US ESPN 1 (A)":                       "espn 1",
		"Paramount Network (West)":            "paramount network west",
		"NBC | Sports-HD":                     "nbc sports",
		"PH A2Z  (C)":                         "a 2 z",
		"US":                                  "us",
		"PH RUSH PBA (FHD) (C)":               "rush pba",
		"AU Sky News Australia (D)":           "sky news australia",
		"MLB Network (North America) [Event]": "mlb network",
	}

	for input, want := range tests {
		require.Equal(t, want, normalizeChannelName(input), input)
	}
}

func TestExtractRegion(t *testing.T) {
	tests := map[string]string{
		"US: CNN":           "us",
		"USA  TBS":          "us",
		"AU FOX SPORTS 502": "au",
		"UKHD Sky Sports+":  "uk",
		"Sky Sports Main":   "",
		"ESPN":              "",
		"NZ: Sky Sport 1":   "nz",
		"US":                "",
		"Carib ESPN (D)":    "carib",
	}

	for input, want := range tests {
		require.Equal(t, want, extractRegion(input), input)
	}
}

func TestRegionFromID(t *testing.T) {
	require.Equal(t, "us", regionFromID("cnn.us"))
	require.Equal(t, "us", regionFromID("MLB.Network.HD.us2"))
	require.Equal(t, "au", regionFromID("foxsports502.au"))
	require.Equal(t, "uk", regionFromID("bbc1.gb"))
	require.Equal(t, "", regionFromID("8249"))
	require.Equal(t, "", regionFromID(""))
}

func TestChannelXML_KeepsAllDisplayNames(t *testing.T) {
	src := `<tv>
  <channel id="foxsports501.au">
    <display-name>Fox Sports 501</display-name>
    <display-name>AU: FOX SPORTS 501</display-name>
    <display-name>AU (KAYO) Fox Sports 501 Cricket</display-name>
    <icon src="http://logo/fs501.png"/>
  </channel>
</tv>`

	tv, err := Parse([]byte(src))
	require.NoError(t, err)
	require.Len(t, tv.Channels, 1)

	ch := tv.Channels[0]
	require.Equal(t, "Fox Sports 501", ch.DisplayName, "first display-name is the preferred one")
	require.Equal(t, []string{"AU: FOX SPORTS 501", "AU (KAYO) Fox Sports 501 Cricket"}, ch.Aliases)
	require.Equal(t, "http://logo/fs501.png", ch.Icon.Src)

	out, err := Marshal(tv)
	require.NoError(t, err)
	require.Equal(t, 3, strings.Count(string(out), "<display-name>"))

	again, err := Parse(out)
	require.NoError(t, err)
	require.Equal(t, tv.Channels, again.Channels)
}

func TestProgrammeXML_KeepsRichFields(t *testing.T) {
	src := `<tv>
  <channel id="hgtv.us"><display-name>HGTV</display-name></channel>
  <programme channel="hgtv.us" start="20261130100000 +0000" stop="20261130110000 +0000">
    <title>Fixer Upper</title>
    <sub-title>The Barn House</sub-title>
    <desc>Chip and Jo renovate a barn.</desc>
    <date>2016</date>
    <category>Home</category>
    <category>Reality</category>
    <icon src="http://img/fixer.jpg"/>
    <episode-num system="xmltv_ns">3.11.</episode-num>
    <episode-num system="onscreen">S04E12</episode-num>
    <previously-shown start="20160101000000"/>
  </programme>
</tv>`

	tv, err := Parse([]byte(src))
	require.NoError(t, err)

	filtered := FilterForMerge(newTestLogger(), tv, []m3u.Channel{{Name: "US: HGTV", Group: "USA Premium"}})
	require.Len(t, filtered.EPG.Programs, 1)

	p := filtered.EPG.Programs[0]
	require.Equal(t, "The Barn House", p.SubTitle)
	require.Equal(t, "2016", p.Date)
	require.Equal(t, []string{"Home", "Reality", "USA Premium"}, p.Categories, "source genres kept, M3U group added")
	require.Equal(t, "http://img/fixer.jpg", p.Icon.Src)
	require.Equal(t, []EpisodeNum{{System: "xmltv_ns", Value: "3.11."}, {System: "onscreen", Value: "S04E12"}}, p.EpisodeNums)
	require.NotNil(t, p.PreviouslyShown)
	require.Nil(t, p.New)

	out, err := Marshal(filtered.EPG)
	require.NoError(t, err)

	xml := string(out)
	xml = xml[strings.Index(xml, "<programme"):]
	// DTD order: title, sub-title, desc, date, category, icon, episode-num, previously-shown.
	order := []string{"<title>", "<sub-title>", "<desc>", "<date>", "<category>", "<icon", "<episode-num", "<previously-shown"}
	last := -1

	for _, tag := range order {
		pos := strings.Index(xml, tag)
		require.Greater(t, pos, last, "%s out of XMLTV order", tag)
		last = pos
	}
}

func TestMergeEPGs_RenamesToM3UNameAndDropsAliases(t *testing.T) {
	epgData := &TV{
		Channels: []Channel{{ID: "cnn.us", DisplayName: "CNN", Aliases: []string{"CNN HD", "US: CNN"}}},
		Programs: []Programme{prog("cnn.us", "1", "News"), prog("cnn.us", "1", "Dup start")},
	}

	result := FilterForMerge(newTestLogger(), epgData, []m3u.Channel{{Name: "US: CNN"}})
	merged := MergeEPGs([]*FilterResult{result})

	require.Len(t, merged.Channels, 1)
	require.Equal(t, "US: CNN", merged.Channels[0].DisplayName)
	require.Empty(t, merged.Channels[0].Aliases)
	require.Len(t, merged.Programs, 1, "programmes with the same start are deduplicated")
}

func TestMergeEPGs_FirstSourceOwnsChannel(t *testing.T) {
	m3uChannels := []m3u.Channel{{Name: "US: CNN"}}

	first := FilterForMerge(newTestLogger(), &TV{
		Channels: []Channel{{ID: "cnn.us", DisplayName: "CNN"}},
		Programs: []Programme{prog("cnn.us", "1", "A")},
	}, m3uChannels)
	second := FilterForMerge(newTestLogger(), &TV{
		Channels: []Channel{{ID: "cnn.backup", DisplayName: "CNN"}},
		Programs: []Programme{prog("cnn.backup", "1", "A again"), prog("cnn.backup", "2", "B")},
	}, m3uChannels)

	merged := MergeEPGs([]*FilterResult{first, second})

	require.Equal(t, map[string]string{"cnn.us": "US: CNN"}, merged.ChannelMap)
	require.Len(t, merged.Programs, 2, "second source fills the gap at start 2 only")

	for _, p := range merged.Programs {
		require.Equal(t, "cnn.us", p.Channel)
	}
}

func TestMatch_AliasWithConflictingNumberIsIgnored(t *testing.T) {
	epgData := &TV{
		Channels: []Channel{{ID: "foxsports501.au", DisplayName: "Fox Sports 501", Aliases: []string{"AU: FOX SPORTS 508"}}},
		Programs: []Programme{prog("foxsports501.au", "1", "x")},
	}

	got := matchesByName(t, epgData, []m3u.Channel{{Name: "AU: FOX SPORTS 508"}, {Name: "AU (KAYO) Fox Sports 501 (D)"}})

	require.NotContains(t, got, "AU: FOX SPORTS 508")
	require.Equal(t, "foxsports501.au", got["AU (KAYO) Fox Sports 501 (D)"].SourceID)
}

func TestMatch_CrossRegionOnlyForSingleRegionNames(t *testing.T) {
	epgData := &TV{
		Channels: []Channel{
			{ID: "lfctv.uk", DisplayName: "LFCTV"},
			{ID: "hgtv.us", DisplayName: "HGTV"},
			{ID: "hgtv.ca", DisplayName: "HGTV"},
			{ID: "abc.au", DisplayName: "ABC"},
			{ID: "channel9.sa", DisplayName: "Channel 9"},
		},
		Programs: []Programme{
			prog("lfctv.uk", "1", "l"), prog("hgtv.us", "1", "h"), prog("hgtv.ca", "1", "h"),
			prog("abc.au", "1", "a"), prog("channel9.sa", "1", "c"),
		},
	}

	got := matchesByName(t, epgData, []m3u.Channel{
		{Name: "AU (KAYO) LFCTV (D)", Group: "Australia Sports"},
		{Name: "PH HGTV (C)", Group: "Philippines"},
		{Name: "USA  ABC", Group: "United States"},
		{Name: "AU (9Now) Channel 9 (QLD)", Group: "Australia"},
	})

	require.Equal(t, "lfctv.uk", got["AU (KAYO) LFCTV (D)"].SourceID)
	require.Equal(t, MatchCrossRegion, got["AU (KAYO) LFCTV (D)"].Method)
	require.NotContains(t, got, "PH HGTV (C)", "a network in several regions is never crossed")
	require.NotContains(t, got, "USA  ABC", "short generic names are never crossed")
	require.NotContains(t, got, "AU (9Now) Channel 9 (QLD)", "numbered/generic names are local, never crossed")
}

func TestFilterSource_SameAsParseThenFilter(t *testing.T) {
	src := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tv generator-info-name="test">
  <channel id="espn.us"><display-name>ESPN</display-name><icon src="http://logo/espn.png"/></channel>
  <channel id="cnn.us"><display-name>CNN</display-name><display-name>US: CNN</display-name></channel>
  <channel id="unused.uk"><display-name>Unused</display-name></channel>
  <programme channel="espn.us" start="1" stop="2"><title>SportsCenter</title><episode-num system="onscreen">E1</episode-num></programme>
  <programme channel="unused.uk" start="1" stop="2"><title>Skipped</title></programme>
  <programme channel="cnn.us" start="1" stop="2"><title>News</title><category>News</category></programme>
  <programme channel="espn.us" start="2" stop="3"><title>NFL Live</title></programme>
</tv>`)

	channels := []m3u.Channel{
		{Name: "US: ESPN", Group: "US Sports"},
		{Name: "USA  ESPN", Group: "US Sports"},
		{Name: "US: CNN", Group: "US News"},
		{Name: "Nothing", Group: "Other"},
	}

	parsed, err := Parse(src)
	require.NoError(t, err)

	want := FilterForMerge(newTestLogger(), parsed, channels)

	got, err := FilterSource(newTestLogger(), src, channels)
	require.NoError(t, err)

	require.Equal(t, want.Matches, got.Matches)
	require.Equal(t, want.ChannelMap, got.ChannelMap)
	require.Equal(t, want.EPG.Channels, got.EPG.Channels)
	require.Equal(t, want.EPG.Programs, got.EPG.Programs)
	require.Len(t, got.EPG.Programs, 5, "2 ESPN programmes x 2 feeds + 1 CNN, unused channel skipped")
}

func TestFilterSource_RejectsBrokenXML(t *testing.T) {
	_, err := FilterSource(newTestLogger(), []byte(`<tv><channel id="a"><display-name>A</display-name>`), nil)
	require.Error(t, err)
}

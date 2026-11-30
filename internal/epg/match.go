package epg

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/savid/iptv/internal/m3u"
	"github.com/sirupsen/logrus"
)

// Match methods, in the order they are tried.
const (
	MatchByTVGID           = "tvg-id"
	MatchByName            = "display-name"
	MatchByNormalized      = "normalized"
	MatchByAlias           = "alias"
	MatchByNormalizedAlias = "normalized-alias"
	MatchCrossRegion       = "cross-region"
)

// minCrossRegionKey keeps short generic names ("abc", "tlc", "9") from ever
// matching across regions.
const minCrossRegionKey = 4

// genericTokens mark names that are reused by unrelated local broadcasters
// ("Channel 9" is Nine in Australia and someone else elsewhere), so such
// names never match across regions.
var genericTokens = map[string]bool{
	fillerChannel: true, "tv": true, "news": true, "sport": true, "sports": true,
	"network": true, "one": true, "plus": true, "movies": true, "kids": true, "music": true,
}

// crossRegionSafe reports whether a normalized name is distinctive enough to
// match a guide filed under another country: no numbers, no generic words.
func crossRegionSafe(key string) bool {
	if len(key) < minCrossRegionKey || numberRe.MatchString(key) {
		return false
	}

	for _, token := range strings.Fields(key) {
		if genericTokens[token] {
			return false
		}
	}

	return true
}

// ChannelMatch links one M3U channel (by name) to one EPG channel.
//
// Several M3U channels may share a source EPG channel (backup feeds, HD/SD
// variants of one network); each gets its own OutputID so Plex can map every
// lineup entry to its own guide channel.
type ChannelMatch struct {
	M3UName    string
	Method     string
	EPGIndex   int    // index into the source TV.Channels
	SourceID   string // EPG channel id programmes are copied from
	OutputID   string // id used for this M3U channel in the filtered EPG
	Programmes int    // programmes the source channel has
}

// Region codes.
const (
	regionUS = "us"
	regionAU = "au"
	regionUK = "uk"
	regionNZ = "nz"
	regionPH = "ph"
	regionCA = "ca"
)

// regionTokens are leading name tokens that denote a country/region.
var regionTokens = map[string]string{
	"us": regionUS, "usa": regionUS,
	"au": regionAU, "aus": regionAU,
	"uk": regionUK, "gb": regionUK,
	"nz": regionNZ, "ph": regionPH, "ca": regionCA, "mx": "mx", "br": "br",
	"id": "id", "my": "my", "ie": "ie",
	"carib": "carib", "latin": "latin", "world": "world",
}

// qualityTokens carry no identity and are dropped anywhere in a name.
var qualityTokens = map[string]bool{
	"hd": true, "fhd": true, "uhd": true, "sd": true, "4k": true, "8k": true,
	"hevc": true, "h264": true, "h265": true, "hdr": true,
	"1080p": true, "1080i": true, "720p": true, "2160p": true, "50fps": true, "60fps": true,
	"backup": true, "raw": true, "vip": true,
	// East is the default US feed; West/Pacific feeds stay distinct (see feedTokens).
	"east": true,
}

// fillerTokens are dropped too, unless nothing with letters would remain:
// "TLC CHANNEL" is "TLC", but "Channel 9" stays "channel 9".
var fillerTokens = map[string]bool{fillerChannel: true}

const fillerChannel = "channel"

// feedTokens mark an alternate timezone feed. A candidate carrying one is only
// preferred when the M3U name carries it too.
var feedTokens = map[string]bool{"west": true, "pacific": true}

var (
	bracketRe     = regexp.MustCompile(`\(([^)]*)\)|\[([^\]]*)\]`)
	separatorRe   = regexp.MustCompile(`[:|•·_/\\,"'*!?]+|\s-\s|-`)
	gluedRe       = regexp.MustCompile(`^(us|usa|uk|au|aus|nz)(hd|sd|fhd|uhd|4k)$`)
	idRegionRe    = regexp.MustCompile(`\.([a-z]{2})\d*$`)
	numberRe      = regexp.MustCompile(`\d+`)
	letterRe      = regexp.MustCompile(`\pL`)
	letterDigitRe = regexp.MustCompile(`(\pL)(\d)`)
	digitLetterRe = regexp.MustCompile(`(\d)(\pL)`)
)

// nameTokens lowercases a name, drops bracketed tags (keeping a West/Pacific
// feed marker) and splits on separators.
func nameTokens(name string) []string {
	s := strings.ToLower(name)
	s = bracketRe.ReplaceAllStringFunc(s, func(tag string) string {
		for feed := range feedTokens {
			if strings.Contains(tag, feed) {
				return " " + feed + " "
			}
		}

		return " "
	})
	s = strings.ReplaceAll(s, ".", "") // "Racing.com" == "RACINGCOM"
	s = separatorRe.ReplaceAllString(s, " ")

	return strings.Fields(s)
}

// normalizeChannelName reduces a channel name to its identity: no region
// prefix, quality markers or bracketed tags, lowercase, single-spaced.
// "US: ESPN 1 (HD) (S)", "USA  ESPN 1 FHD" and "ESPN 1" all give "espn 1".
func normalizeChannelName(name string) string {
	tokens := nameTokens(name)

	// Strip leading quality tokens and at most one region token, but never
	// the whole name, and never a region that is part of the name itself:
	// "USA Network" stays "usa network" instead of becoming "network".
	strippedRegion := false

	for len(tokens) > 1 {
		head := tokens[0]

		_, isRegion := regionTokens[head]
		isRegion = isRegion || gluedRe.MatchString(head)

		if qualityTokens[head] {
			tokens = tokens[1:]

			continue
		}

		if isRegion && !strippedRegion && !allGeneric(tokens[1:]) {
			tokens = tokens[1:]
			strippedRegion = true

			continue
		}

		break
	}

	return finishNormalize(tokens)
}

// allGeneric reports whether every non-quality token is a generic word.
func allGeneric(tokens []string) bool {
	for _, token := range tokens {
		if !qualityTokens[token] && !genericTokens[token] {
			return false
		}
	}

	return true
}

// finishNormalize drops quality and filler tokens and splits letter/digit runs.
func finishNormalize(tokens []string) string {
	kept := tokens[:0:0]

	for _, token := range tokens {
		if !qualityTokens[token] {
			kept = append(kept, token)
		}
	}

	if withoutFiller := dropFiller(kept); hasLetters(withoutFiller) {
		kept = withoutFiller
	}

	if len(kept) == 0 {
		kept = tokens
	}

	// "ESPN2" == "ESPN 2", "7two" == "7 TWO", "9Go!" == "9 GO".
	out := strings.Join(kept, " ")
	out = letterDigitRe.ReplaceAllString(out, "$1 $2")
	out = digitLetterRe.ReplaceAllString(out, "$1 $2")

	return strings.Join(strings.Fields(out), " ")
}

func dropFiller(tokens []string) []string {
	out := make([]string, 0, len(tokens))

	for _, token := range tokens {
		if !fillerTokens[token] {
			out = append(out, token)
		}
	}

	return out
}

func hasLetters(tokens []string) bool {
	for _, token := range tokens {
		if letterRe.MatchString(token) {
			return true
		}
	}

	return false
}

// extractRegion returns the region from a name's leading token ("US: CNN",
// "AU FOX SPORTS 502", "UKHD Sky Sports"), or "".
func extractRegion(name string) string {
	tokens := nameTokens(name)
	if len(tokens) < 2 {
		return ""
	}

	if region, ok := regionTokens[tokens[0]]; ok {
		return region
	}

	if m := gluedRe.FindStringSubmatch(tokens[0]); m != nil {
		return regionTokens[m[1]]
	}

	return ""
}

// regionFromGroup infers a region from an M3U group-title such as
// "Australia Sports", "US News" or "Sky New Zealand".
func regionFromGroup(group string) string {
	g := " " + strings.ToLower(group) + " "

	switch {
	case strings.Contains(g, "australia"):
		return regionAU
	case strings.Contains(g, "new zealand"):
		return regionNZ
	case strings.Contains(g, "united states"), strings.Contains(g, " usa "), strings.Contains(g, " us "):
		return regionUS
	case strings.Contains(g, "united kingdom"), strings.Contains(g, " uk "):
		return regionUK
	case strings.Contains(g, "philippines"):
		return regionPH
	case strings.Contains(g, "canada"):
		return regionCA
	}

	return ""
}

// regionFromID reads the country code XMLTV ids commonly end with
// ("cnn.us", "foxsports502.au", "MLB.Network.HD.us2").
func regionFromID(id string) string {
	m := idRegionRe.FindStringSubmatch(strings.ToLower(id))
	if m == nil {
		return ""
	}

	if region, ok := regionTokens[m[1]]; ok {
		return region
	}

	return m[1]
}

func m3uRegion(ch m3u.Channel) string {
	for _, region := range []string{
		extractRegion(ch.Name),
		extractRegion(ch.TVGName),
		regionFromID(ch.TVGID),
		regionFromGroup(ch.Group),
	} {
		if region != "" {
			return region
		}
	}

	return ""
}

func exactKey(name string) string {
	return strings.Join(strings.Fields(strings.ToLower(name)), " ")
}

func hasFeedToken(name string) bool {
	for _, token := range nameTokens(name) {
		if feedTokens[token] {
			return true
		}
	}

	return false
}

// epgIndex holds lookups over the source EPG channels.
type epgIndex struct {
	channels  []Channel
	progCount map[string]int
	byID      map[string][]int
	byIDLower map[string][]int
	// Primary display names are the source's own name for a channel; aliases
	// are often an aggregator's guesses (one US "ABC 5" entry lists 200+ names,
	// including NBC stations), so they are only used when primaries fail.
	byExact      map[string][]int
	byNorm       map[string][]int
	byExactAlias map[string][]int
	byNormAlias  map[string][]int
	regions      []string
	feedMarked   []bool
}

func newEPGIndex(channels []Channel, progCount map[string]int) *epgIndex {
	idx := &epgIndex{
		channels:     channels,
		progCount:    progCount,
		byID:         make(map[string][]int, len(channels)),
		byIDLower:    make(map[string][]int, len(channels)),
		byExact:      make(map[string][]int, len(channels)),
		byNorm:       make(map[string][]int, len(channels)),
		byExactAlias: make(map[string][]int, len(channels)*2),
		byNormAlias:  make(map[string][]int, len(channels)*2),
		regions:      make([]string, len(channels)),
		feedMarked:   make([]bool, len(channels)),
	}

	for i, ch := range channels {
		if ch.ID != "" {
			idx.byID[ch.ID] = append(idx.byID[ch.ID], i)
			lower := strings.ToLower(ch.ID)
			idx.byIDLower[lower] = append(idx.byIDLower[lower], i)
		}

		region := regionFromID(ch.ID)

		addNames(idx.byExact, idx.byNorm, i, []string{ch.DisplayName})
		addNames(idx.byExactAlias, idx.byNormAlias, i, ch.Aliases)

		for _, name := range ch.Names() {
			if region != "" {
				break
			}

			region = extractRegion(name)
		}

		idx.regions[i] = region
		idx.feedMarked[i] = hasFeedToken(ch.DisplayName)
	}

	return idx
}

// addNames indexes names of channel i by exact and normalized key, once each.
func addNames(exact, norm map[string][]int, i int, names []string) {
	seen := make(map[string]bool, 2*len(names))

	for _, name := range names {
		if key := exactKey(name); key != "" && !seen["e:"+key] {
			seen["e:"+key] = true
			exact[key] = append(exact[key], i)
		}

		if key := normalizeChannelName(name); key != "" && !seen["n:"+key] {
			seen["n:"+key] = true
			norm[key] = append(norm[key], i)
		}
	}
}

// withoutNumberConflict drops candidates whose primary name carries different
// channel numbers than name: an alias saying "FOX SPORTS 508" on the
// "Fox Sports 501" channel is an aggregator mistake, not evidence.
func (x *epgIndex) withoutNumberConflict(candidates []int, name string) []int {
	want := strings.Join(numberRe.FindAllString(normalizeChannelName(name), -1), " ")
	if want == "" {
		return candidates
	}

	kept := make([]int, 0, len(candidates))

	for _, i := range candidates {
		have := strings.Join(numberRe.FindAllString(normalizeChannelName(x.channels[i].DisplayName), -1), " ")
		if have == "" || have == want {
			kept = append(kept, i)
		}
	}

	return kept
}

// regionCount counts distinct known regions among candidates with programmes.
func (x *epgIndex) regionCount(candidates []int) int {
	regions := make(map[string]bool, 2)

	for _, i := range candidates {
		if x.programmes(i) > 0 && x.regions[i] != "" {
			regions[x.regions[i]] = true
		}
	}

	return len(regions)
}

func (x *epgIndex) programmes(i int) int {
	return x.progCount[x.channels[i].ID]
}

// best picks the most suitable candidate, or -1.
//
// With requireRegion, a candidate whose known region differs from the M3U
// channel's known region is rejected (US "ABC" must not get Australia's ABC).
// Then: has programmes, same region, not an unrequested West/Pacific feed,
// more programmes, earliest in the source.
func (x *epgIndex) best(candidates []int, region string, wantFeed, requireRegion bool) int {
	type scored struct {
		idx                         int
		hasProgs, sameRegion, okFed bool
		progs                       int
	}

	pool := make([]scored, 0, len(candidates))

	for _, i := range candidates {
		epgRegion := x.regions[i]
		if requireRegion && region != "" && epgRegion != "" && epgRegion != region {
			continue
		}

		progs := x.programmes(i)
		pool = append(pool, scored{
			idx:        i,
			hasProgs:   progs > 0,
			sameRegion: region != "" && epgRegion == region,
			okFed:      wantFeed || !x.feedMarked[i],
			progs:      progs,
		})
	}

	if len(pool) == 0 {
		return -1
	}

	sort.SliceStable(pool, func(a, b int) bool {
		pa, pb := pool[a], pool[b]
		if pa.hasProgs != pb.hasProgs {
			return pa.hasProgs
		}

		if pa.sameRegion != pb.sameRegion {
			return pa.sameRegion
		}

		if pa.okFed != pb.okFed {
			return pa.okFed
		}

		if pa.progs != pb.progs {
			return pa.progs > pb.progs
		}

		return pa.idx < pb.idx
	})

	return pool[0].idx
}

// matchChannels matches every named M3U channel to the best EPG channel.
// progCount is the number of programmes per EPG channel id. Matches are
// returned in M3U order; channels sharing a name share one match.
func matchChannels(
	log logrus.FieldLogger,
	channels []Channel,
	progCount map[string]int,
	m3uChannels []m3u.Channel,
) []ChannelMatch {
	idx := newEPGIndex(channels, progCount)

	allIDs := make(map[string]bool, len(channels))
	for _, ch := range channels {
		allIDs[ch.ID] = true
	}

	usedOutput := make(map[string]bool, len(m3uChannels))
	seenNames := make(map[string]bool, len(m3uChannels))
	matches := make([]ChannelMatch, 0, len(m3uChannels))

	for _, ch := range m3uChannels {
		if ch.Name == "" || seenNames[ch.Name] {
			continue
		}

		seenNames[ch.Name] = true

		epgIdx, method := findMatch(idx, ch)
		if epgIdx < 0 {
			continue
		}

		src := idx.channels[epgIdx]

		base := src.ID
		if base == "" {
			base = generateChannelID(src.DisplayName)
		}

		// First user of a source channel keeps its id; later ones get "<id>-N",
		// skipping any N that is already a real id in the source.
		outputID := base
		for n := 2; usedOutput[outputID] || (outputID != base && allIDs[outputID]); n++ {
			outputID = fmt.Sprintf("%s-%d", base, n)
		}

		usedOutput[outputID] = true

		matches = append(matches, ChannelMatch{
			M3UName:    ch.Name,
			Method:     method,
			EPGIndex:   epgIdx,
			SourceID:   src.ID,
			OutputID:   outputID,
			Programmes: idx.programmes(epgIdx),
		})

		log.WithFields(logrus.Fields{
			"m3uChannel": ch.Name,
			"epgChannel": src.DisplayName,
			"epgID":      src.ID,
			"method":     method,
		}).Debug("Matched channel")
	}

	logMatchSummary(log, m3uChannels, matches)

	return matches
}

// findMatch tries tvg-id, then exact names, then normalized names. A match
// whose EPG channel has no programmes is only kept if nothing better exists.
func findMatch(idx *epgIndex, ch m3u.Channel) (int, string) {
	region := m3uRegion(ch)
	wantFeed := hasFeedToken(ch.Name)

	fallback, fallbackMethod := -1, ""

	consider := func(candidate int, method string) bool {
		if candidate < 0 {
			return false
		}

		if idx.programmes(candidate) > 0 {
			fallback, fallbackMethod = candidate, method

			return true
		}

		if fallback < 0 {
			fallback, fallbackMethod = candidate, method
		}

		return false
	}

	// 1. tvg-id: the provider's own mapping, trusted regardless of region.
	if ch.TVGID != "" {
		candidates := idx.byID[ch.TVGID]
		if len(candidates) == 0 {
			candidates = idx.byIDLower[strings.ToLower(ch.TVGID)]
		}

		if consider(idx.best(candidates, region, wantFeed, false), MatchByTVGID) {
			return fallback, fallbackMethod
		}
	}

	names := []string{ch.Name}
	if ch.TVGName != "" && ch.TVGName != ch.Name {
		names = append(names, ch.TVGName)
	}

	// 2-5. Names, most trusted evidence first: exact then normalized against
	// each source's primary display name, then the same against aliases.
	tiers := []struct {
		index  map[string][]int
		key    func(string) string
		method string
	}{
		{idx.byExact, exactKey, MatchByName},
		{idx.byNorm, normalizeChannelName, MatchByNormalized},
		{idx.byExactAlias, exactKey, MatchByAlias},
		{idx.byNormAlias, normalizeChannelName, MatchByNormalizedAlias},
	}

	for _, tier := range tiers {
		alias := tier.method == MatchByAlias || tier.method == MatchByNormalizedAlias

		for _, name := range names {
			candidates := tier.index[tier.key(name)]
			if alias {
				candidates = idx.withoutNumberConflict(candidates, name)
			}

			if consider(idx.best(candidates, region, wantFeed, true), tier.method) {
				return fallback, fallbackMethod
			}
		}
	}

	if fallback >= 0 {
		return fallback, fallbackMethod
	}

	// 6. Last resort: an international channel listed under one other country
	// only (LFCTV and MUTV carried on an AU service, guide filed as .uk).
	// A name found in several regions (HGTV: us, ca, uk) is a regional
	// network whose schedules differ, so it is never crossed.
	for _, name := range names {
		key := normalizeChannelName(name)
		if !crossRegionSafe(key) {
			continue
		}

		candidates := idx.byNorm[key]
		if idx.regionCount(candidates) != 1 {
			continue
		}

		if consider(idx.best(candidates, region, wantFeed, false), MatchCrossRegion) {
			return fallback, fallbackMethod
		}
	}

	return fallback, fallbackMethod
}

func logMatchSummary(log logrus.FieldLogger, m3uChannels []m3u.Channel, matches []ChannelMatch) {
	byMethod := make(map[string]int, 3)
	withProgrammes := 0
	matchedNames := make(map[string]bool, len(matches))

	for _, m := range matches {
		byMethod[m.Method]++
		matchedNames[m.M3UName] = true

		if m.Programmes > 0 {
			withProgrammes++
		}
	}

	unmatched := 0
	seen := make(map[string]bool, len(m3uChannels))

	for _, ch := range m3uChannels {
		if ch.Name == "" || seen[ch.Name] {
			continue
		}

		seen[ch.Name] = true

		if !matchedNames[ch.Name] {
			unmatched++

			log.WithField("channel", ch.Name).Debug("Unmatched M3U channel")
		}
	}

	if unmatched > 0 {
		log.WithField("count", unmatched).Warn("M3U channels have no EPG match")
	}

	log.WithFields(logrus.Fields{
		"matched":        len(matches),
		"withProgrammes": withProgrammes,
		"byTVGID":        byMethod[MatchByTVGID],
		"byName":         byMethod[MatchByName],
		"byNormalized":   byMethod[MatchByNormalized],
		"byAlias":        byMethod[MatchByAlias] + byMethod[MatchByNormalizedAlias],
		"crossRegion":    byMethod[MatchCrossRegion],
	}).Info("Matched channels between M3U and EPG")
}

package epg

import (
	"sort"

	"github.com/savid/iptv/internal/m3u"
	"github.com/sirupsen/logrus"
)

// FilterResult holds the result of filtering one EPG source.
type FilterResult struct {
	EPG        *TV
	ChannelMap map[string]string // output channel ID → M3U name
	Matches    []ChannelMatch    // how each M3U channel was matched (diagnostics)
}

// MergeResult holds the merged result from multiple EPG sources.
type MergeResult struct {
	Channels   []Channel
	Programs   []Programme
	ChannelMap map[string]string // output channel ID → M3U name
}

// MergeEPGs merges multiple filtered EPG results with program-level deduplication.
// Priority: earlier EPGs in the slice have higher priority for channel metadata.
// Programs from all EPGs are merged, with duplicates (same start time) skipped.
func MergeEPGs(results []*FilterResult) *MergeResult {
	merged := &MergeResult{
		Channels:   make([]Channel, 0, 100),
		Programs:   make([]Programme, 0, 1000),
		ChannelMap: make(map[string]string, 100),
	}

	// M3U name → primary output ID (first EPG to match owns the channel).
	m3uToEPGID := make(map[string]string, 100)

	// Programs per primary ID, plus start times seen, for deduplication.
	channelPrograms := make(map[string][]Programme, 100)
	seenStarts := make(map[string]map[string]bool, 100)
	order := make([]string, 0, 100)

	for _, r := range results {
		if r == nil || r.EPG == nil {
			continue
		}

		channelsByID := make(map[string]Channel, len(r.EPG.Channels))
		for _, ch := range r.EPG.Channels {
			if _, exists := channelsByID[ch.ID]; !exists {
				channelsByID[ch.ID] = ch
			}
		}

		programsByID := make(map[string][]Programme, len(r.ChannelMap))
		for _, prog := range r.EPG.Programs {
			programsByID[prog.Channel] = append(programsByID[prog.Channel], prog)
		}

		for _, epgID := range sortedKeys(r.ChannelMap) {
			m3uName := r.ChannelMap[epgID]

			// First EPG to match a channel "owns" its metadata.
			if _, exists := m3uToEPGID[m3uName]; !exists {
				m3uToEPGID[m3uName] = epgID
				merged.ChannelMap[epgID] = m3uName
				order = append(order, epgID)

				if ch, ok := channelsByID[epgID]; ok {
					// The M3U name is the only display-name, so Plex can map
					// the HDHomeRun GuideName straight to this guide channel.
					ch.DisplayName = m3uName
					ch.Aliases = nil
					merged.Channels = append(merged.Channels, ch)
				}
			}

			// Merge programs (always, even if channel was already matched by earlier EPG).
			primaryID := m3uToEPGID[m3uName]
			if seenStarts[primaryID] == nil {
				seenStarts[primaryID] = make(map[string]bool, len(programsByID[epgID]))
			}

			for _, prog := range programsByID[epgID] {
				if seenStarts[primaryID][prog.Start] {
					continue
				}

				seenStarts[primaryID][prog.Start] = true
				prog.Channel = primaryID
				channelPrograms[primaryID] = append(channelPrograms[primaryID], prog)
			}
		}
	}

	for _, id := range order {
		merged.Programs = append(merged.Programs, channelPrograms[id]...)
	}

	return merged
}

// AddFakeChannels adds placeholder EPG channels for M3U channels not matched
// by any EPG, and placeholder programmes for channels without any. It returns
// the guide and the full channel map (placeholders included), so every
// playlist entry's tvg-id points at a channel that exists in the guide.
func AddFakeChannels(
	log logrus.FieldLogger,
	epgData *TV,
	m3uChannels []m3u.Channel,
	channelMap map[string]string,
) (*TV, map[string]string) {
	// Build set of channels that have programs.
	channelsWithPrograms := make(map[string]bool, len(epgData.Channels))

	for _, prog := range epgData.Programs {
		channelsWithPrograms[prog.Channel] = true
	}

	newChannelMap := make(map[string]string, len(channelMap))

	for k, v := range channelMap {
		newChannelMap[k] = v
	}

	fakeChannels := generateFakeEPGData(log, m3uChannels, channelMap)
	for _, fake := range fakeChannels {
		newChannelMap[fake.ID] = fake.DisplayName
	}

	// Combine existing channels with fake channels.
	allChannels := make([]Channel, 0, len(epgData.Channels)+len(fakeChannels))
	allChannels = append(allChannels, epgData.Channels...)
	allChannels = append(allChannels, fakeChannels...)

	// Generate fake programs for channels without program data.
	fakePrograms := generateFakePrograms(allChannels, channelsWithPrograms, buildCategoryMap(m3uChannels), newChannelMap)

	allPrograms := make([]Programme, 0, len(epgData.Programs)+len(fakePrograms))
	allPrograms = append(allPrograms, epgData.Programs...)
	allPrograms = append(allPrograms, fakePrograms...)

	return &TV{
		XMLName:  epgData.XMLName,
		Channels: allChannels,
		Programs: allPrograms,
	}, newChannelMap
}

// sortedKeys returns map keys in a stable order, so output doesn't depend on
// Go's randomized map iteration.
func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}

	sort.Strings(keys)

	return keys
}

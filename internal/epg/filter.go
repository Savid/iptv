package epg

import (
	"bytes"
	"crypto/md5" //nolint:gosec // MD5 is used for ID generation, not security
	"encoding/xml"
	"errors"
	"fmt"
	"io"

	"github.com/savid/iptv/internal/m3u"
	"github.com/sirupsen/logrus"
)

// FilterForMerge filters EPG data without generating fake channels.
// Used when merging multiple EPG sources - fake data is added after merging.
func FilterForMerge(log logrus.FieldLogger, epgData *TV, m3uChannels []m3u.Channel) *FilterResult {
	matches := matchChannels(log, epgData.Channels, countProgrammes(epgData.Programs), m3uChannels)
	channels, programs, channelIDMap := buildFiltered(epgData, m3uChannels, matches)

	return &FilterResult{
		EPG: &TV{
			XMLName:  epgData.XMLName,
			Channels: channels,
			Programs: programs,
		},
		ChannelMap: channelIDMap,
		Matches:    matches,
	}
}

// Filter filters EPG data to only include channels and programs that match the M3U playlist.
// Unmatched M3U channels get a placeholder channel, and channels without
// programmes a placeholder programme. Returns the filtered EPG and a map of
// channel IDs to M3U channel names.
func Filter(log logrus.FieldLogger, epgData *TV, m3uChannels []m3u.Channel) (*TV, map[string]string) {
	matches := matchChannels(log, epgData.Channels, countProgrammes(epgData.Programs), m3uChannels)
	channels, programs, channelIDMap := buildFiltered(epgData, m3uChannels, matches)

	channelsWithPrograms := make(map[string]bool, len(channels))
	for _, prog := range programs {
		channelsWithPrograms[prog.Channel] = true
	}

	// Generate EPG channel entries for unmatched M3U channels (no guide data, but channel exists).
	fakeChannels := generateFakeEPGData(log, m3uChannels, channelIDMap)
	channels = append(channels, fakeChannels...)

	for _, fakeChannel := range fakeChannels {
		channelIDMap[fakeChannel.ID] = fakeChannel.DisplayName
	}

	// Generate fake programs for channels without program data.
	categoryMap := buildCategoryMap(m3uChannels)
	fakePrograms := generateFakePrograms(channels, channelsWithPrograms, categoryMap, channelIDMap)
	programs = append(programs, fakePrograms...)

	return &TV{
		XMLName:  epgData.XMLName,
		Channels: channels,
		Programs: programs,
	}, channelIDMap
}

// XMLTV element and attribute names.
const (
	xmlChannel   = "channel"
	xmlProgramme = "programme"
)

// FilterSource parses an XMLTV document and filters it for the playlist
// without materialising the whole guide. Pass one reads every <channel> and
// only counts programmes (bodies skipped); after matching, pass two decodes
// just the programmes of matched channels. A 150MB guide with ~500k
// programmes then costs memory for the few thousand that are kept.
func FilterSource(log logrus.FieldLogger, data []byte, m3uChannels []m3u.Channel) (*FilterResult, error) {
	return FilterSourceReader(log, func() (io.Reader, error) { return bytes.NewReader(data), nil }, m3uChannels)
}

// FilterSourceReader is FilterSource over a document that open can produce
// twice, e.g. by decompressing the same gzipped bytes once per pass, so the
// uncompressed guide is never held in memory.
func FilterSourceReader(
	log logrus.FieldLogger,
	open func() (io.Reader, error),
	m3uChannels []m3u.Channel,
) (*FilterResult, error) {
	channels := make([]Channel, 0, 1024)
	progCount := make(map[string]int, 1024)

	err := scanXMLTV(open, func(d *xml.Decoder, start xml.StartElement) error {
		switch start.Name.Local {
		case xmlChannel:
			var ch Channel
			if err := d.DecodeElement(&ch, &start); err != nil {
				return err
			}

			channels = append(channels, ch)
		case xmlProgramme:
			progCount[attr(start, xmlChannel)]++

			return d.Skip()
		default:
			return d.Skip()
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("failed to parse EPG XML: %w", err)
	}

	matches := matchChannels(log, channels, progCount, m3uChannels)

	wanted := make(map[string]bool, len(matches))
	for _, m := range matches {
		wanted[m.SourceID] = true
	}

	programs := make([]Programme, 0, len(matches)*64)

	err = scanXMLTV(open, func(d *xml.Decoder, start xml.StartElement) error {
		if start.Name.Local != xmlProgramme || !wanted[attr(start, xmlChannel)] {
			return d.Skip()
		}

		var prog Programme
		if decodeErr := d.DecodeElement(&prog, &start); decodeErr != nil {
			return decodeErr
		}

		programs = append(programs, prog)

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("failed to parse EPG XML: %w", err)
	}

	source := &TV{Channels: channels, Programs: programs}
	outChannels, outPrograms, channelIDMap := buildFiltered(source, m3uChannels, matches)

	return &FilterResult{
		EPG:        &TV{Channels: outChannels, Programs: outPrograms},
		ChannelMap: channelIDMap,
		Matches:    matches,
	}, nil
}

// scanXMLTV calls fn for every element directly inside <tv>; fn must consume
// the element (DecodeElement or Skip).
func scanXMLTV(open func() (io.Reader, error), fn func(*xml.Decoder, xml.StartElement) error) error {
	r, err := open()
	if err != nil {
		return err
	}

	d := xml.NewDecoder(r)
	depth := 0

	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			if depth != 0 {
				return io.ErrUnexpectedEOF
			}

			return nil
		}

		if err != nil {
			return err
		}

		switch t := tok.(type) {
		case xml.StartElement:
			if depth == 0 {
				depth++

				continue
			}

			if err := fn(d, t); err != nil {
				return err
			}
		case xml.EndElement:
			depth--
		}
	}
}

func attr(start xml.StartElement, name string) string {
	for _, a := range start.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}

	return ""
}

func countProgrammes(programs []Programme) map[string]int {
	counts := make(map[string]int, 256)
	for _, prog := range programs {
		counts[prog.Channel]++
	}

	return counts
}

// buildFiltered turns matches into output channels and programmes. Each match
// gets a copy of its source channel under its OutputID and a copy of the
// source's programmes, tagged with the M3U group as an extra category.
func buildFiltered(
	epgData *TV,
	m3uChannels []m3u.Channel,
	matches []ChannelMatch,
) ([]Channel, []Programme, map[string]string) {
	categoryMap := buildCategoryMap(m3uChannels)

	programsBySource := make(map[string][]int, len(matches))
	wanted := make(map[string]bool, len(matches))

	for _, m := range matches {
		wanted[m.SourceID] = true
	}

	for i, prog := range epgData.Programs {
		if wanted[prog.Channel] {
			programsBySource[prog.Channel] = append(programsBySource[prog.Channel], i)
		}
	}

	channels := make([]Channel, 0, len(matches))
	channelIDMap := make(map[string]string, len(matches))
	programs := make([]Programme, 0, len(matches)*64)

	for _, m := range matches {
		ch := epgData.Channels[m.EPGIndex]
		ch.ID = m.OutputID
		ch.Aliases = append([]string(nil), ch.Aliases...)

		channels = append(channels, ch)
		channelIDMap[m.OutputID] = m.M3UName

		category := categoryMap[m.M3UName]

		for _, progIdx := range programsBySource[m.SourceID] {
			prog := epgData.Programs[progIdx]
			prog.Channel = m.OutputID
			prog.Categories = append([]string(nil), prog.Categories...)
			prog.AddCategory(category)
			programs = append(programs, prog)
		}
	}

	return channels, programs, channelIDMap
}

// buildCategoryMap creates a map from channel name to category (group-title from M3U).
func buildCategoryMap(m3uChannels []m3u.Channel) map[string]string {
	categoryMap := make(map[string]string, len(m3uChannels))

	for _, channel := range m3uChannels {
		if channel.Name != "" && channel.Group != "" {
			categoryMap[channel.Name] = channel.Group
		}
	}

	return categoryMap
}

func generateFakeEPGData(
	log logrus.FieldLogger,
	m3uChannels []m3u.Channel,
	channelIDMap map[string]string,
) []Channel {
	// Build set of matched M3U names from channelIDMap values.
	matchedM3UNames := make(map[string]bool, len(channelIDMap))

	for _, m3uName := range channelIDMap {
		matchedM3UNames[m3uName] = true
	}

	fakeChannels := make([]Channel, 0, len(m3uChannels))

	for _, m3uChannel := range m3uChannels {
		if matchedM3UNames[m3uChannel.Name] || m3uChannel.Name == "" {
			continue
		}

		matchedM3UNames[m3uChannel.Name] = true

		fakeChannels = append(fakeChannels, Channel{
			ID:          generateChannelID(m3uChannel.Name),
			DisplayName: m3uChannel.Name,
			Icon:        Icon{Src: m3uChannel.TVGLogo},
		})
	}

	if len(fakeChannels) > 0 {
		log.WithField("count", len(fakeChannels)).Info("Created EPG channel entries for unmatched M3U channels (no guide data)")
	}

	return fakeChannels
}

// generateFakePrograms creates placeholder program entries for channels without program data.
func generateFakePrograms(
	channels []Channel,
	channelsWithPrograms map[string]bool,
	categoryMap map[string]string,
	channelIDMap map[string]string,
) []Programme {
	fakePrograms := make([]Programme, 0)

	for _, ch := range channels {
		if channelsWithPrograms[ch.ID] {
			continue
		}

		displayName := ch.DisplayName
		if name, ok := channelIDMap[ch.ID]; ok {
			displayName = name
		}

		fakeProgram := Programme{
			Channel:     ch.ID,
			Start:       "20260101000000 +0000",
			Stop:        "20260101235959 +0000",
			Title:       displayName,
			Description: "No programme information available",
		}
		fakeProgram.AddCategory(categoryMap[displayName])

		fakePrograms = append(fakePrograms, fakeProgram)
	}

	return fakePrograms
}

func generateChannelID(displayName string) string {
	hash := md5.Sum([]byte(displayName)) //nolint:gosec // MD5 is fine for ID generation

	return fmt.Sprintf("%x", hash)
}

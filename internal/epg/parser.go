// Package epg provides parsing and filtering for EPG (Electronic Program Guide) XML data.
package epg

import (
	"encoding/xml"
	"fmt"
)

// TV represents the root element of an XMLTV EPG file.
type TV struct {
	XMLName  xml.Name    `xml:"tv"`
	Channels []Channel   `xml:"channel"`
	Programs []Programme `xml:"programme"`
}

// Channel represents a channel in the EPG.
//
// XMLTV allows several <display-name> elements per channel, the first being the
// preferred one. DisplayName holds that first name and Aliases holds the rest,
// so matching can use every name a source publishes. (A plain string field
// would silently keep only the last <display-name>, which is often the least
// useful alias.)
type Channel struct {
	ID          string
	DisplayName string
	Aliases     []string
	Icon        Icon
}

// channelXML is the wire format of Channel.
type channelXML struct {
	ID           string   `xml:"id,attr"`
	DisplayNames []string `xml:"display-name"`
	Icon         Icon     `xml:"icon"`
}

// UnmarshalXML keeps every <display-name>: the first as DisplayName, the rest as Aliases.
func (c *Channel) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	var raw channelXML
	if err := d.DecodeElement(&raw, &start); err != nil {
		return err
	}

	c.ID = raw.ID
	c.Icon = raw.Icon
	c.DisplayName = ""
	c.Aliases = nil

	if len(raw.DisplayNames) > 0 {
		c.DisplayName = raw.DisplayNames[0]
		c.Aliases = raw.DisplayNames[1:]
	}

	return nil
}

// MarshalXML writes DisplayName first, then any aliases.
func (c Channel) MarshalXML(e *xml.Encoder, start xml.StartElement) error {
	raw := channelXML{ID: c.ID, Icon: c.Icon}

	if c.DisplayName != "" {
		raw.DisplayNames = append(raw.DisplayNames, c.DisplayName)
	}

	raw.DisplayNames = append(raw.DisplayNames, c.Aliases...)

	return e.EncodeElement(raw, start)
}

// Names returns every display name of the channel, preferred one first.
func (c Channel) Names() []string {
	names := make([]string, 0, 1+len(c.Aliases))

	if c.DisplayName != "" {
		names = append(names, c.DisplayName)
	}

	for _, alias := range c.Aliases {
		if alias != "" {
			names = append(names, alias)
		}
	}

	return names
}

// Icon represents a channel or programme icon.
type Icon struct {
	Src string `xml:"src,attr"`
}

// EpisodeNum is an XMLTV <episode-num>, e.g. system="xmltv_ns" or "onscreen".
type EpisodeNum struct {
	System string `xml:"system,attr,omitempty"`
	Value  string `xml:",chardata"`
}

// PreviouslyShown marks a repeat airing.
type PreviouslyShown struct {
	Start string `xml:"start,attr,omitempty"`
}

// Programme represents a programme/show in the EPG.
//
// Field order follows the XMLTV DTD so the output stays valid. Sub-title,
// episode numbers, icons and the new/previously-shown flags are kept so Plex
// can show episode details and artwork.
type Programme struct {
	Channel         string           `xml:"channel,attr"`
	Start           string           `xml:"start,attr"`
	Stop            string           `xml:"stop,attr"`
	Title           string           `xml:"title"`
	SubTitle        string           `xml:"sub-title,omitempty"`
	Description     string           `xml:"desc"`
	Date            string           `xml:"date,omitempty"`
	Categories      []string         `xml:"category,omitempty"`
	Icon            *Icon            `xml:"icon,omitempty"`
	EpisodeNums     []EpisodeNum     `xml:"episode-num,omitempty"`
	PreviouslyShown *PreviouslyShown `xml:"previously-shown,omitempty"`
	New             *struct{}        `xml:"new,omitempty"`
}

// AddCategory appends a category unless it is already present.
func (p *Programme) AddCategory(category string) {
	if category == "" {
		return
	}

	for _, existing := range p.Categories {
		if existing == category {
			return
		}
	}

	p.Categories = append(p.Categories, category)
}

// Parse parses EPG XML data into a TV structure.
func Parse(data []byte) (*TV, error) {
	var tv TV
	if err := xml.Unmarshal(data, &tv); err != nil {
		return nil, fmt.Errorf("failed to parse EPG XML: %w", err)
	}

	return &tv, nil
}

// Marshal serializes the TV structure to XML.
func Marshal(tv *TV) ([]byte, error) {
	data, err := xml.MarshalIndent(tv, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("failed to marshal EPG XML: %w", err)
	}

	return append([]byte(xml.Header), data...), nil
}

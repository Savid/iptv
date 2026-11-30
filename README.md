# IPTV Proxy

Go-based IPTV proxy with HDHomeRun emulation for Plex Live TV integration.

## Build

```bash
go build -o iptv ./cmd/
```

## Usage

```bash
./iptv --m3u <URL> --epg <URL> --base <URL> [options]
```

### Required Flags

| Flag | Description |
|------|-------------|
| `--m3u` | M3U playlist URL |
| `--epg` | XMLTV EPG URL |
| `--base` | Base URL for stream redirects |

### Optional Flags

| Flag | Default | Description |
|------|---------|-------------|
| `--bind` | `0.0.0.0` | Bind address |
| `--port` | `8080` | Port number |
| `--log-level` | `info` | Log level (debug, info, warn, error) |
| `--tuner-count` | `2` | Virtual tuners to advertise |
| `--device-id` | `iptv-proxy-001` | HDHomeRun device ID |
| `--device-name` | `IPTV-Proxy` | Device name shown in Plex |
| `--refresh` | `30m` | Data refresh interval (the EPG is re-downloaded each time; keep it ≥ 30m) |

### Examples

Basic usage:

```bash
./iptv --m3u https://provider.com/playlist.m3u \
       --epg https://provider.com/epg.xml \
       --base http://192.168.1.1:8080
```

With custom settings:

```bash
./iptv --m3u https://provider.com/playlist.m3u \
       --epg https://provider.com/epg.xml \
       --base http://iptv.local:8080 \
       --port 8080 \
       --tuner-count 4 \
       --device-name "My IPTV" \
       --log-level debug
```

## Endpoints

### HDHomeRun Discovery

- `GET /discover.json` - Device discovery
- `GET /lineup.json` - Channel lineup
- `GET /lineup_status.json` - Scan status
- `GET /auto/v{channel}` - Stream redirect

### Group-Based Virtual Devices

Channels are grouped by `group-title` attribute, each exposed as a separate device:

- `GET /{group-slug}/discover.json`
- `GET /{group-slug}/lineup.json`

### Data

- `GET /iptv.m3u` - The playlist with `tvg-id`s set to the matched guide channels (stream URLs are the provider's)
- `GET /epg.xml` - Filtered EPG data, one guide channel per playlist channel
- `GET /health` - Health check (`lastSync` is UTC RFC 3339)

## Channel Matching

Each M3U channel is matched to the best EPG channel, trying in order:

1. **tvg-id**: the provider's own mapping, if that id exists in the EPG
2. **display-name**: exact (case/space-insensitive) match on an EPG channel's primary name
3. **normalized**: match after stripping region prefixes (`US:`, `USA `, `AU (KAYO)`, `UKHD`), quality markers (`HD`, `FHD`, `(S)`, `(D)`), filler (`CHANNEL`) and splitting `ESPN2` into `ESPN 2`
4. **alias** / **normalized-alias**: the same against an EPG channel's other `<display-name>`s, which aggregators often fill with guesses
5. **cross-region**: only for distinctive names that exist under one other country (e.g. `LFCTV` filed as `.uk`)

Rules that keep matches correct:

- Regions must agree when both are known (from a name prefix, the M3U group, or an EPG id suffix like `.us`): US `ABC` never gets Australia's `ABC`
- Candidates with programmes win, then same region, then the East feed unless the name asks for West/Pacific
- Several playlist channels may share one EPG channel (backup feeds, HD/SD variants); each gets its own guide channel id (`espn.us`, `espn.us-2`, ...)
- An alias whose channel number conflicts with the primary name (`FOX SPORTS 508` on `Fox Sports 501`) is ignored

Programmes keep their sub-title, episode numbers, icons, date and genres, with the M3U group added as a category.

## Matcher Tool

Debug channel matching between M3U and EPG (paths or URLs):

```bash
go run ./cmd/matcher --m3u <M3U> --epg <EPG>
go run ./cmd/matcher --m3u <M3U> --epg <EPG> --unmatched   # only channels without guide data
```

It runs the server's matching and lists each channel's match method, EPG channel and programme count, channels with no match (with similar EPG names), and a summary.

## Plex Setup

1. Start the proxy with your M3U/EPG URLs
2. In Plex, go to Settings → Live TV & DVR
3. Add device manually using `<base-url>` (eg. `http://iptv.local:8080`)
4. Plex will discover the virtual HDHomeRun tuner
5. For guide data, select XMLTV and use `<base-url>/epg.xml` (eg. `http://iptv.local:8080/epg.xml`)

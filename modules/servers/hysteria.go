package servers

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// Adapted from BROray v3.5.13-r11 areas/servers/{parse,build,xrayconfig}.go.
const defaultHysteriaHopInterval = 30

// net/url accepts only a single port. Substitute the initial endpoint before
// parsing the URL, leaving the password, query and fragment untouched.
func hysteriaURL(link string) (*url.URL, string, error) {
	scheme, body, _ := strings.Cut(link, "://")
	end := strings.IndexAny(body, "/?#")
	if end < 0 {
		end = len(body)
	}
	authority := body[:end]
	hostPort := authority[strings.LastIndexByte(authority, '@')+1:]
	_, raw, err := net.SplitHostPort(hostPort)
	if err != nil {
		return nil, "", ErrInvalid
	}
	ports := ""
	if strings.ContainsAny(raw, ",-") {
		ports, err = hysteriaPorts(raw)
		if err != nil {
			return nil, "", err
		}
		first := ports[:strings.IndexAny(ports, ",-")]
		link = scheme + "://" + strings.TrimSuffix(authority, raw) + first + body[end:]
	}
	u, err := url.Parse(link)
	return u, ports, err
}

func hysteriaPorts(raw string) (string, error) {
	items := strings.Split(raw, ",")
	if len(items) > 128 {
		return "", ErrInvalid
	}
	for i, item := range items {
		parts := strings.Split(item, "-")
		if len(parts) > 2 {
			return "", ErrInvalid
		}
		var prev uint64
		for j, part := range parts {
			n, err := strconv.ParseUint(part, 10, 16)
			if err != nil || len(part) > 5 || n == 0 || n < prev {
				return "", ErrInvalid
			}
			parts[j] = strconv.FormatUint(n, 10)
			prev = n
		}
		items[i] = strings.Join(parts, "-")
	}
	return strings.Join(items, ","), nil
}

func parseHysteriaOptions(s *Server, v url.Values, ports string) error {
	if v.Has("mport") || v.Has("ports") {
		hops, err := hysteriaPorts(q(v, "mport", "ports"))
		if err != nil || len(v["mport"])+len(v["ports"]) != 1 || ports != "" && hops != ports {
			return fmt.Errorf("%w: mport", ErrInvalid)
		}
		ports = hops
	}
	s.Hysteria.Ports = ports
	if v.Has("mportHopInt") {
		seconds, err := strconv.ParseUint(v.Get("mportHopInt"), 10, 31)
		if err != nil || seconds < 5 || ports == "" || len(v["mportHopInt"]) != 1 {
			return fmt.Errorf("%w: mportHopInt", ErrInvalid)
		}
		if seconds != defaultHysteriaHopInterval {
			s.Hysteria.PortHopInterval = int(seconds)
		}
	}
	defaults := [2]uint64{512, 1200}
	sizes := defaults
	for i, key := range []string{"minPacketSize", "maxPacketSize"} {
		if !v.Has(key) {
			continue
		}
		value, err := strconv.ParseUint(v.Get(key), 10, 16)
		if s.Hysteria.Obfs != "gecko" || len(v[key]) != 1 || err != nil || value == 0 || value > 2048 {
			return fmt.Errorf("%w: %s", ErrInvalid, key)
		}
		sizes[i] = value
	}
	if sizes[0] > sizes[1] {
		return fmt.Errorf("%w: minPacketSize exceeds maxPacketSize", ErrInvalid)
	}
	if sizes != defaults {
		s.Hysteria.GeckoPacketSize = fmt.Sprintf("%d-%d", sizes[0], sizes[1])
	}
	return nil
}

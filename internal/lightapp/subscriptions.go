package lightapp

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/BROadmin/broray-light/internal/lightinstall"
	"github.com/BROadmin/broray-light/internal/lightstate"
	"github.com/BROadmin/broray-light/modules/servers"
)

const importLimit = 2 << 20

func trimSubscriptionBody(data []byte) []byte {
	return bytes.TrimSpace(bytes.TrimPrefix(bytes.TrimSpace(data), []byte{0xef, 0xbb, 0xbf}))
}

type skippedLines struct {
	count    int
	examples []string
}

func (s *skippedLines) add(line int, err error) {
	s.count++
	if len(s.examples) == 8 {
		return
	}
	// Parser errors can contain credentials. Only expose fixed categories.
	reason := "некорректная ссылка или параметры"
	if errors.Is(err, servers.ErrUnsupported) {
		reason = "неподдерживаемый протокол"
	}
	s.examples = append(s.examples, fmt.Sprintf("строка %d — %s", line, reason))
}

func (s skippedLines) summary(valid int) string {
	msg := fmt.Sprintf("Корректных записей %d из %d. Пропущено %d. %s", valid, valid+s.count, s.count, strings.Join(s.examples, ". "))
	if n := s.count - len(s.examples); n > 0 {
		msg += fmt.Sprintf(". Других ошибок %d", n)
	}
	return msg + "."
}

func parseProfiles(data []byte, allowEmpty bool) ([]servers.Server, error) {
	return parseList(data, allowEmpty, nil)
}

func parseList(data []byte, allowEmpty bool, skipped *skippedLines) ([]servers.Server, error) {
	if len(data) > importLimit {
		return nil, errors.New("server list exceeds size limit")
	}
	// Preserve physical line numbers, including leading blank lines.
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	if len(data) == 0 || !utf8.Valid(data) {
		return nil, errors.New("empty or invalid UTF-8 server list")
	}
	if !bytes.Contains(data, []byte("://")) {
		base := strings.Join(strings.Fields(string(data)), "")
		for _, decoder := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
			decoded, err := decoder.DecodeString(base)
			decoded = bytes.TrimPrefix(decoded, []byte{0xef, 0xbb, 0xbf})
			if err == nil && utf8.Valid(decoded) && (bytes.Contains(decoded, []byte("://")) || allowEmpty && bytes.Equal(trimSubscriptionBody(decoded), []byte("[]"))) {
				data = decoded
				break
			}
		}
	}
	if allowEmpty && bytes.Equal(trimSubscriptionBody(data), []byte("[]")) {
		return nil, nil
	}
	var profiles []servers.Server
	var i, entries int
	for line := range strings.SplitSeq(string(data), "\n") {
		i++
		line = strings.TrimPrefix(strings.TrimSpace(line), "\ufeff")
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		entries++
		if entries > 2048 {
			return nil, errors.New("server list exceeds 2048 entries")
		}
		if len(line) > 64<<10 || len(line) > 8192 && !strings.EqualFold(line[:8], "vless://") {
			return nil, fmt.Errorf("server link too long on line %d", i)
		}
		profile, err := servers.ParseLink(line)
		if err != nil {
			if skipped == nil {
				return nil, fmt.Errorf("invalid or unsupported server on line %d", i)
			}
			skipped.add(i, err)
			continue
		}
		profiles = append(profiles, profile)
	}
	if len(profiles) == 0 {
		if skipped != nil && skipped.count > 0 {
			return nil, errors.New("Импорт отменён. " + skipped.summary(0))
		}
		return nil, errors.New("server list contains no valid nodes")
	}
	return profiles, nil
}

func subscriptionURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.Fragment != "" || u.User != nil || len(raw) > 8192 {
		return "", errors.New("provide an HTTP or HTTPS subscription URL")
	}
	u.Host = strings.ToLower(u.Host)
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String(), nil
}

var subscriptionHTTP = &http.Client{
	Timeout: 18 * time.Second,
	Transport: &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 7 * time.Second}).DialContext,
		TLSHandshakeTimeout:   7 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 4 || (via[0].URL.Scheme == "https" && req.URL.Scheme != "https") {
			return errors.New("subscription redirect rejected")
		}
		_, err := subscriptionURL(req.URL.String())
		return err
	},
}

func fetchProfiles(ctx context.Context, raw string, skipped *skippedLines) ([]servers.Server, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, errors.New("subscription URL rejected")
	}
	req.Header.Set("User-Agent", "BROray-Light/"+Version)
	response, err := subscriptionHTTP.Do(req)
	if err != nil {
		return nil, errors.New("subscription download failed")
	}
	defer response.Body.Close()
	// Even a 200 response may contain a byte range that looks like a
	// valid smaller subscription. It must not retire the other nodes.
	if response.StatusCode == http.StatusPartialContent || len(response.Header.Values("Content-Range")) != 0 {
		return nil, errors.New("subscription returned partial data")
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("subscription returned HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, importLimit+1))
	if err != nil || len(data) > importLimit {
		return nil, errors.New("subscription is unreadable or too large")
	}
	return parseList(data, true, skipped)
}

func (a *App) refresh(ctx context.Context, id string) error {
	_, err := a.refreshSubscription(ctx, id, false)
	return err
}

func (a *App) refreshSubscription(ctx context.Context, id string, manual bool) (string, error) {
	a.mu.Lock()
	i := a.state.FindSubscription(id)
	if i < 0 {
		a.mu.Unlock()
		return "", errors.New("unknown subscription")
	}
	original := a.state.Subscriptions[i]
	a.mu.Unlock()

	var skipped skippedLines
	profiles, err := fetchProfiles(ctx, original.URL, &skipped)
	if err != nil {
		return "", err
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err := NoFullProduct(a.root); err != nil {
		return "", err
	}
	if lightinstall.Pending(a.root) {
		return "", errors.New("installation is awaiting confirmation")
	}
	next := a.state.Clone()
	i = next.FindSubscription(id)
	if i < 0 || next.Subscriptions[i] != original {
		return "", errors.New("subscription changed while downloading; refresh it again")
	}
	var warning string
	if skipped.count != 0 {
		// Editing a URL resets RefreshedAt but retains the previous nodes.
		existing := !original.RefreshedAt.IsZero() || slices.ContainsFunc(next.Servers, func(entry lightstate.Entry) bool {
			return slices.Contains(entry.Sources, id)
		})
		warning = skipped.summary(len(profiles))
		if existing || !manual {
			if existing {
				warning = "Каталог сохранён без изменений. " + warning
			} else {
				warning = "Нажмите «Обновить», чтобы импортировать корректные записи. " + warning
			}
			a.subscriptionWarnings[id] = warning
			return "", errors.New(warning)
		}
		warning = "Подписка импортирована частично. " + warning
	}
	next.Subscriptions[i].RefreshedAt = time.Now().UTC()
	next.Refresh(id, profiles)
	if len(next.Servers) > 4096 {
		return "", errors.New("catalogue exceeds 4096 servers")
	}
	if err := a.reconcileSubscription(ctx, next); err != nil {
		return "", err
	}
	if warning != "" {
		a.subscriptionWarnings[id] = warning
	} else {
		delete(a.subscriptionWarnings, id)
	}
	return warning, nil
}

func (a *App) refreshDue(ctx context.Context) {
	if lightinstall.Pending(a.root) {
		return
	}
	a.mu.Lock()
	var id string
	now := time.Now()
	for _, sub := range a.state.Subscriptions {
		age := now.Sub(sub.RefreshedAt)
		if sub.RefreshMinutes > 0 && (age < 0 || age >= time.Duration(sub.RefreshMinutes)*time.Minute) {
			// Rotate on failures too, without modifying durable last-success evidence.
			if last, ok := a.refreshAttempts[sub.ID]; !ok || last.After(now) || now.Sub(last) >= time.Minute {
				id = sub.ID
				a.refreshAttempts[id] = now
				break
			}
		}
	}
	a.mu.Unlock()
	if id != "" {
		_ = a.refresh(ctx, id)
	}
}

func (a *App) setSubscription(ctx context.Context, id, name, raw string, minutes int, remove bool) error {
	next := a.state.Clone()
	i := next.FindSubscription(id)
	if remove {
		if i < 0 {
			return errors.New("unknown subscription")
		}
		delete(a.refreshAttempts, id)
		delete(a.subscriptionWarnings, id)
		next.Subscriptions = slices.Delete(next.Subscriptions, i, i+1)
		next.Refresh(id, nil)
		return a.reconcileSubscription(ctx, next)
	}
	if len(name) > 120 || minutes < 0 || minutes > 10080 || (minutes != 0 && minutes < 5) {
		return errors.New("invalid subscription name or refresh interval (5–10080 minutes, or 0 for manual refresh)")
	}
	canonical, err := subscriptionURL(raw)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(next.Subscriptions, func(s lightstate.Subscription) bool { return s.URL == canonical && s.ID != id }) {
		return errors.New("subscription URL already exists")
	}
	if name == "" {
		name = "Subscription"
	}
	if id == "" {
		next.Subscriptions = append(next.Subscriptions, lightstate.Subscription{ID: servers.NewID(), Name: name, URL: canonical, RefreshMinutes: minutes})
	} else {
		if i < 0 {
			return errors.New("unknown subscription")
		}
		next.Subscriptions[i].Name = name
		next.Subscriptions[i].RefreshMinutes = minutes
		if next.Subscriptions[i].URL != canonical {
			// Keep the old validated snapshot until a successful fetch of the new URL.
			next.Subscriptions[i].RefreshedAt = time.Time{}
			next.Subscriptions[i].URL = canonical
			delete(a.subscriptionWarnings, id)
		}
	}
	_, err = a.save(next)
	return err
}

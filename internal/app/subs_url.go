package app

import (
	"context"
	"errors"
	"slices"
	"strings"

	"ferry/internal/convert"
)

func (s *Subs) AddFromURL(ctx context.Context, name, raw string, autoUpdate bool) (Subscription, error) {
	return s.AddFromURLWithUA(ctx, name, raw, autoUpdate, "")
}

func (s *Subs) AddFromURLWithUA(ctx context.Context, name, raw string, autoUpdate bool, customUA string) (Subscription, error) {
	cleanURL, err := subscriptionURL(raw)
	if err != nil {
		return Subscription{}, err
	}
	fragmentName := subscriptionURLFragment(raw)
	cleanRaw := cleanURL.String()
	customUA = strings.TrimSpace(customUA)
	if len(customUA) > 256 || strings.ContainsAny(customUA, "\r\n\x00") {
		return Subscription{}, errors.New("订阅 User-Agent 无效")
	}
	s.session.mu.Lock()
	settings := s.session.settings
	s.session.mu.Unlock()
	ua := effectiveSubUA(customUA, settings.SubscriptionUA)
	proxyURL := s.session.runningProxyURL(ctx)
	body, headers, err := fetchSubscriptionWithOptions(ctx, cleanRaw, ua, proxyURL, settings.GitHubMirror)
	if err != nil {
		return Subscription{}, err
	}
	parsed, err := convert.ParseText(string(body))
	if err != nil {
		return Subscription{}, err
	}
	if strings.TrimSpace(name) == "" {
		name = profileTitle(headers)
	}
	if strings.TrimSpace(name) == "" {
		name = contentDispositionTitle(headers)
	}
	if strings.TrimSpace(name) == "" {
		name = fragmentName
	}
	name, err = subName(name)
	if err != nil {
		return Subscription{}, err
	}
	view := subscriptionMetadata(headers, cleanRaw, ua, autoUpdate, settings.SubscriptionUpdateHours)
	applyDetectedUsage(&view, string(body), parsed.Nodes)
	return s.add(ctx, name, parsed, cleanRaw, customUA, view)
}

func (s *Subs) Rename(_ context.Context, id, name string) error {
	name, err := subName(name)
	if err != nil {
		return err
	}
	s.session.mu.Lock()
	defer s.session.mu.Unlock()
	next := s.session.snapshot()
	i := savedSubIndex(next, id)
	if i < 0 {
		return errors.New("订阅不存在")
	}
	next.Subs[i].View.Name = name
	return s.session.commit(next)
}

func (s *Subs) SetAutoUpdate(_ context.Context, id string, on bool, hours int) error {
	if hours < 1 || hours > 720 {
		return errors.New("订阅更新间隔须在 1 到 720 小时之间")
	}
	s.session.mu.Lock()
	defer s.session.mu.Unlock()
	next := s.session.snapshot()
	i := savedSubIndex(next, id)
	if i < 0 {
		return errors.New("订阅不存在")
	}
	if on && next.Subs[i].URL == "" {
		return errors.New("手动导入的节点没有订阅地址，无法自动更新")
	}
	next.Subs[i].View.AutoUpdate, next.Subs[i].View.IntervalHours = on, hours
	return s.session.commit(next)
}

func (s *Subs) SetUserAgent(_ context.Context, id, ua string) error {
	ua = strings.TrimSpace(ua)
	if len(ua) > 256 || strings.ContainsAny(ua, "\r\n\x00") {
		return errors.New("订阅 User-Agent 无效")
	}
	s.session.mu.Lock()
	defer s.session.mu.Unlock()
	next := s.session.snapshot()
	i := savedSubIndex(next, id)
	if i < 0 {
		return errors.New("订阅不存在")
	}
	if next.Subs[i].URL == "" {
		return errors.New("手动导入的节点没有订阅地址，无法设置 User-Agent")
	}
	next.Subs[i].CustomUA = ua
	next.Subs[i].View.UserAgent = effectiveSubUA(ua, next.Settings.SubscriptionUA)
	return s.session.commit(next)
}

func effectiveSubUA(custom, global string) string {
	if custom != "" {
		return custom
	}
	return global
}

func savedSubIndex(state savedSession, id string) int {
	return slices.IndexFunc(state.Subs, func(sub savedSubscription) bool { return sub.View.ID == id })
}

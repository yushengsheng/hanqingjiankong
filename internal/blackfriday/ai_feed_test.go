package blackfriday

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestAIOffersDirectVendorAndExpiration(t *testing.T) {
	now := time.Date(2026, 12, 23, 14, 0, 0, 0, beijing)
	valid := aiOffer{
		Title: "OpenAI Skydive 假期限免：每周免费 60 分钟", Vendor: "OpenAI", Kind: "perk",
		Category: "assistant", Status: "active", Verified: "official", PromoCode: "SAVE",
		SourceURL:   "https://help.openai.com/skydive?utm_source=news&model=example&ref=promo",
		PublishedAt: "2026-12-22T09:30:00Z", Deadline: "2027-01-02T10:00:00-08:00",
	}
	valid.Price.Text = "每周免费 60 分钟；活动结束后按原价计费"
	discount := valid
	discount.SourceURL = "https://openai.com/other"
	tests := []aiOffer{valid, discount}
	for _, change := range []func(*aiOffer){
		func(o *aiOffer) { o.Verified = "community" },
		func(o *aiOffer) { o.Verification.NeedsReview = true },
		func(o *aiOffer) { o.Kind = "news" },
		func(o *aiOffer) { o.Category = "news" },
		func(o *aiOffer) { o.Status = "expired" },
		func(o *aiOffer) { o.Deadline = "2026-12-23T05:59:59Z" },
		func(o *aiOffer) { o.Deadline = "2026-12-23T06:00:00Z" },
		func(o *aiOffer) { o.Deadline = "2026-02-30" },
		func(o *aiOffer) { o.Deadline = ""; o.PublishedAt = "2026-11-24T08:00:00Z" },
		func(o *aiOffer) { o.Deadline = ""; o.Ongoing = true; o.PublishedAt = "2026-09-30T18:00:00Z" },
		func(o *aiOffer) { o.PublishedAt = "2026-12-24T12:00:00Z" },
		func(o *aiOffer) { o.SourceURL = "https://openai.com.invalid/" },
		func(o *aiOffer) { o.SourceURL = "http://openai.com/" },
		func(o *aiOffer) { o.Title = "免费试用，名额已领完" },
		func(o *aiOffer) { o.Title = "优惠代充" },
		func(o *aiOffer) { o.Title = "普通模型发布" },
		func(o *aiOffer) { o.Title = "轻量云服务器免费申请" },
	} {
		bad := valid
		bad.Title = "模型免费试用"
		change(&bad)
		tests = append(tests, bad)
	}
	body, err := json.Marshal(map[string]any{"updatedAt": now, "items": tests})
	if err != nil {
		t.Fatal(err)
	}
	deals, err := parseAIOffers(body, now)
	if err != nil || len(deals) != 1 {
		t.Fatalf("expected exactly one current vendor offer, got %d, %v", len(deals), err)
	}
	d := deals[0]
	if d.Cat != "AI Agent" || d.URL != "https://help.openai.com/skydive?model=example" || d.Expires != "2027-01-03" || d.ExpiresAt != "2027-01-03T02:00:00+08:00" || d.Price != "每周免费 60 分钟" || d.Note != "活动结束后按原价计费" || d.Code != "SAVE" || d.Verified != "" {
		t.Fatal("incorrect classification, offer, link or deadline")
	}
	if _, err := parseAIOffers(body, now.AddDate(0, 0, 8)); err == nil {
		t.Error("stale publisher feed accepted")
	}
}

func TestExpiringAIOnlyPublishesDatedLeads(t *testing.T) {
	const item = `<item><title>[2026-12-24 截止] TRAE 编程助手限免</title>
		<link>https://jidan.si/free/9-trae?ref=ad</link>
		<description>截止日期：2026-12-24；额度：免费使用七天。活动详情。</description></item>`
	xml := "<rss><channel>" + item + item +
		strings.ReplaceAll(strings.ReplaceAll(item, "2026-12-24", "2026-12-22"), "9-trae", "8-trae") +
		strings.ReplaceAll(strings.ReplaceAll(item, "TRAE", "Kiro"), "jidan.si/free/9", "jidan.si.invalid/free/7") +
		strings.ReplaceAll(strings.ReplaceAll(item, "TRAE", "厂商代购"), "9-trae", "6-trae") +
		"</channel></rss>"
	deals, err := parseExpiringAI([]byte(xml), time.Date(2026, 12, 23, 12, 0, 0, 0, beijing))
	if err != nil || len(deals) != 1 {
		t.Fatalf("expected one dated lead, got %d, %v", len(deals), err)
	}
	d := deals[0]
	if d.Cat != "AI 编程" || d.Kind != "待核实" || d.Verified != "" || d.Price != "免费使用七天" || d.URL != "https://jidan.si/free/9-trae" {
		t.Fatal("wrong source or terms for community lead")
	}
	for _, f := range aiFeeds() {
		if _, err := f.parse([]byte("<html>busy</html>"), time.Now()); err == nil {
			t.Error("accepted invalid response")
		}
	}
}

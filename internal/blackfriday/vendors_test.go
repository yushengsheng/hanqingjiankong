package blackfriday

import (
	"strings"
	"testing"
	"time"
)

func officialFeed(t *testing.T, name string) feed {
	t.Helper()
	for _, f := range vendorFeeds() {
		if f.name == name+"（官方）" {
			return f
		}
	}
	t.Fatalf("missing source %q", name)
	return feed{}
}

func TestVendorPriceChangeAndWithdrawal(t *testing.T) {
	f := officialFeed(t, "ElevenLabs")
	day := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	body := `<title>ElevenLabs Pricing</title>
	    <script>Creator Billed monthly $1 first month Then $9 per month</script>
	    <h2>Creator</h2> Popular Billed monthly <b>&#36;6.50</b> first month
	    Then $18 per month`
	offers, err := f.parse([]byte(body), day)
	if err != nil || len(offers) != 1 || offers[0].Price != "首月 6.50 美元" || offers[0].Orig != "18 美元/月" {
		t.Fatalf("unexpected initial price: %+v / %v", offers, err)
	}
	body = strings.ReplaceAll(body, "6.50", "5")
	offers, err = f.parse([]byte(body), day.AddDate(0, 0, 1))
	if err != nil || len(offers) != 1 || offers[0].Price != "首月 5 美元" ||
		offers[0].URL != f.url || offers[0].Verified != "2026-12-24" {
		t.Fatalf("price change not captured: %+v / %v", offers, err)
	}
	body = strings.Split(body, "<h2>")[0] + "<p>Creator $18 per month</p>"
	if got, err := f.parse([]byte(body), day); err != nil || len(got) != 0 {
		t.Fatal("offer withdrawn but still present in a script")
	}
	if _, err := f.parse([]byte("<title>Just a moment...</title>"), day); err == nil {
		t.Fatal("unrecognized response treated as an empty promotion page")
	}
}

func TestVendorCampaignDeadline(t *testing.T) {
	f := officialFeed(t, "GitHub Copilot Fusion")
	day := time.Date(2026, 12, 31, 23, 0, 0, 0, beijing)
	body := []byte("Through December 31, 2026, users on paid Copilot plans receive a 25% discount on model costs when using Copilot Fusion.")
	offers, err := f.parse(body, day)
	if err != nil || len(offers) != 1 || offers[0].Price != "模型费减 25%" || offers[0].Expires != "2026-12-31" {
		t.Fatalf("missing discount or deadline: %+v / %v", offers, err)
	}
	if got, err := f.parse(body, day.Add(time.Hour)); err != nil || len(got) != 0 {
		t.Fatal("expired campaign leaked from an unchanged page")
	}
	extended := strings.Replace(string(body), "December 31, 2026", "January 15, 2027", 1)
	if got, err := f.parse([]byte(extended), day.Add(time.Hour)); err != nil || len(got) != 1 || got[0].Expires != "2027-01-15" {
		t.Fatal("the page extended the promotion but the original deadline was retained")
	}
}

func TestVendorChineseNewCustomerAndFreeOffer(t *testing.T) {
	f := officialFeed(t, "阿里云 百炼")
	body := []byte("新人免费额度 首次开通阿里云百炼可获取新人专属免费额度。免费额度的有效期为 <strong>60</strong> 天")
	items, err := f.parse(body, time.Now())
	if err != nil || len(items) != 1 || items[0].Price != "60 天免费额度" || items[0].Kind != "免费额度" || items[0].Expires != "" {
		t.Fatalf("per-customer eligibility should not set a global expiry: %+v / %v", items, err)
	}
}

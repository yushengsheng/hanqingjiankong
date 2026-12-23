package blackfriday

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/pb33f/go-yaml"
)

func parseRadar(body []byte, now time.Time) ([]Deal, error) {
	var radar struct {
		Updated string
		Items   []Deal
	}
	if json.Unmarshal(body, &radar) != nil || radar.Items == nil {
		return nil, errors.New("invalid radar feed")
	}
	if stamp, err := time.ParseInLocation(time.DateOnly, firstWord(radar.Updated), beijing); err != nil || stamp.After(now.Add(24*time.Hour)) || now.Sub(stamp) > 7*24*time.Hour {
		return nil, errors.New("outdated radar feed")
	}
	var items []Deal
	for _, d := range radar.Items {
		if !active(d, now) {
			continue
		}
		if d.Brand == "" {
			d.Brand = firstWord(d.Name)
			if b, _, ok := strings.Cut(d.Brand, "（"); ok {
				d.Brand = b
			}
		}
		d.Brand = aiBrand(d.Brand)
		switch d.Brand {
		case "iPhone":
			d.Brand = "Apple"
		case "Surface":
			d.Brand = "Microsoft"
		}
		switch {
		case strings.HasPrefix(d.Name, "GitHub Copilot"):
			d.Cat = "AI 编程"
		case d.Brand == "Midjourney" || strings.HasPrefix(d.Name, "Adobe Firefly"):
			d.Cat = "AI 创作"
		case d.Cat == "AI软件":
			d.Cat = "AI 订阅"
		}
		switch {
		case strings.Contains(d.Note, "邀请码") || strings.Contains(d.Note, "推荐计划") || strings.Contains(d.Name, "推荐链接") || strings.Contains(d.Note, "走本链接"):
			// Keep referral-only conditions tied to the page explaining them.
			d.URL = "https://hei5.life404.cc/?q=" + url.QueryEscape(firstWord(d.Name))
			d.Kind = "邀请福利"
		case d.Expires != "" || strings.Contains(d.Ends, "售完") || strings.Contains(d.Ends, "促销"):
			d.Kind = "限时优惠"
		case d.Price == "$0" || strings.Contains(d.Price, "免费"):
			d.Kind = "免费额度"
		case d.Orig != "":
			d.Kind = "套餐折扣"
		default:
			d.Kind = "常规方案"
		}
		if strings.HasPrefix(d.URL, "https://app.cloudcone.com/") {
			d.URL = "https://www.cloudcone.com/"
			if strings.Contains(d.Name, "BF-26-SSD") {
				d.URL = "https://pull.hello.cloudcone.com/bf-2026-ssd-vps-sale/"
			}
		}
		items = append(items, d)
	}
	return items, nil
}

func firstWord(s string) string {
	word, _, _ := strings.Cut(strings.TrimSpace(s), " ")
	return word
}

// The annual CC0 list includes previous promotions. Publish only entries with
// a recognizable end date and never infer the offer period from the file name.
func developerFeed(now time.Time) feed {
	year := now.Year()
	if now.Month() == time.January {
		year--
	}
	return feed{name: fmt.Sprintf("GitHub 开发者黑五 %d", year),
		url: fmt.Sprintf("https://raw.githubusercontent.com/tushargugnani/awesome-black-friday-for-developers/main/deals/%d.yaml", year), parse: parseDeveloper}
}

var (
	devDescription = regexp.MustCompile(`(?m)^[ \t]+description:.*$`)
	devDates       = regexp.MustCompile(`(?i)\((?:until |ends |([A-Za-z]{3} \d{1,2})(?:, (\d{4}))? - )([A-Za-z]{3} \d{1,2}, \d{4})(?: UTC)?\)`)
	devCode        = regexp.MustCompile(`(?i)\bwith code ([a-z0-9_-]+)`)
	devSaving      = regexp.MustCompile(`(?i)\b(\d{1,2})% off\b`)
)

func parseDeveloper(data []byte, now time.Time) ([]Deal, error) {
	var list struct {
		Deals []struct{ Name, URL, Offer, Category string }
	}
	// Some descriptions in the public file contain unquoted ": " or Markdown.
	// They are not offer fields and must not make the entire feed unreadable.
	data = devDescription.ReplaceAll(data, nil)
	if yaml.Unmarshal(data, &list) != nil || list.Deals == nil {
		return nil, errors.New("invalid developer deals")
	}
	var items []Deal
	for _, v := range list.Deals {
		m := devDates.FindStringSubmatch(v.Offer)
		if m == nil {
			continue
		}
		const layout = "Jan 2, 2006"
		end, err := time.ParseInLocation(layout, m[3], beijing)
		if err != nil || !now.Before(end.AddDate(0, 0, 1)) {
			continue
		}
		if m[1] != "" {
			year := m[2]
			if year == "" {
				year = strconv.Itoa(end.Year())
			}
			start, err := time.ParseInLocation(layout, m[1]+", "+year, beijing)
			if err != nil || start.After(now) {
				continue
			}
		}
		d := Deal{Brand: v.Name, Name: v.Name, Cat: "开发工具", URL: v.URL, Expires: end.Format(time.DateOnly), Kind: "待核实", Src: "开发者社区收录", Price: "限时特价"}
		switch {
		case strings.HasPrefix(v.Name, "AI ") && v.Category != "courses":
			d.Cat = "AI 创作"
		case v.Category == "hosting":
			d.Cat = "域名建站"
		case v.Category == "design" || v.Category == "ui-kits":
			d.Cat = "设计工具"
		case v.Category == "courses":
			d.Cat = "在线课程"
		}
		if v := devSaving.FindStringSubmatch(v.Offer); v != nil {
			d.Price = "减 " + v[1] + "%"
		}
		if v := devCode.FindStringSubmatch(v.Offer); v != nil {
			d.Code = v[1]
		}
		d.Note = strings.TrimSpace(strings.Replace(v.Offer, m[0], "", 1))
		if strings.HasPrefix(d.Note, "Black Friday ") {
			_, d.Note, _ = strings.Cut(d.Note, ": ")
		}
		items = append(items, d)
	}
	return items, nil
}

func active(d Deal, now time.Time) bool {
	_, valid := activeUntil(d, now)
	return valid
}

// Dates include the full Beijing day. An explicit instant takes precedence.
func activeUntil(d Deal, now time.Time) (time.Time, bool) {
	if d.ExpiresAt != "" {
		end, err := time.Parse(time.RFC3339, d.ExpiresAt)
		return end, err == nil && now.Before(end)
	}
	if d.Expires == "" {
		return time.Time{}, true
	}
	end, err := time.ParseInLocation(time.DateOnly, d.Expires, beijing)
	end = end.AddDate(0, 0, 1)
	return end, err == nil && now.Before(end)
}

func normalize(d Deal, now time.Time) (Deal, bool) {
	for _, field := range []*string{&d.Cat, &d.Name, &d.Brand, &d.Spec, &d.Price, &d.Orig, &d.Code, &d.Region, &d.Ends, &d.Src, &d.Note, &d.Kind} {
		*field = strings.TrimSpace(*field)
		if len(*field) > 2048 {
			return Deal{}, false
		}
	}
	if d.Name == "" || d.Cat == "" || d.Price == "" || !active(d, now) || len(d.URL) > 2048 || strings.Contains(d.URL, "\\") || strings.IndexFunc(d.URL, unicode.IsSpace) >= 0 {
		return Deal{}, false
	}
	u, err := url.Parse(d.URL)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return Deal{}, false
	}
	host := strings.ToLower(u.Hostname())
	if !strings.Contains(host, ".") || net.ParseIP(host) != nil || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".localhost") {
		return Deal{}, false
	}
	q := u.Query()
	for k := range q {
		switch strings.ToLower(k) {
		case "ref", "referral", "aff", "affid", "affiliate", "affiliate_id", "referrer", "fbclid", "gclid", "token", "access_token", "api_key", "secret", "password":
			q.Del(k)
		default:
			if strings.HasPrefix(strings.ToLower(k), "utm_") {
				q.Del(k)
			}
		}
	}
	u.RawQuery = q.Encode()
	d.URL = u.String()
	if _, err := time.Parse(time.DateOnly, d.Verified); err != nil {
		d.Verified = ""
	}
	return d, true
}

func dealKeys(d Deal) [2]string {
	compact := func(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), "")) }
	title := compact(d.Name)
	if strings.HasPrefix(d.Cat, "AI ") {
		for _, rule := range sharedOffers {
			if rule.MatchString(title) {
				title = rule.String()
				break
			}
		}
	}
	return [2]string{"title:" + compact(d.Brand) + "|" + title, "link:" + d.URL + "|" + compact(d.Brand) + "|" + compact(d.Price)}
}

// Match the specific promotion, not just the subscription or the company.
// The same product often has concurrent student, trial and annual offers.
var sharedOffers = []*regexp.Regexp{
	regexp.MustCompile(`copilot(订阅)?fusion`),
	regexp.MustCompile(`copilot(学生|student)`),
	regexp.MustCompile(`claude(假日双倍用量|用量翻倍)`),
	regexp.MustCompile(`elevenlabsstarter`),
	regexp.MustCompile(`workersai(每天|推理)`),
	regexp.MustCompile(`runway(免费版|视频创作试用)`),
	regexp.MustCompile(`百炼新(人|用户).*额度|百炼新用户免费领`),
	regexp.MustCompile(`openrouter免费模型(池|调用)`),
	regexp.MustCompile(`openai(api免费每日额度|数据共享每天免费)`),
	regexp.MustCompile(`google(aipro学生|学生免费领1年aipro)`),
	regexp.MustCompile(`workbuddy国际版deepseekv4\.1`),
	regexp.MustCompile(`kiro(圣诞送10000|付费订阅用户送10k)`),
}

package blackfriday

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"
)

func aiFeeds() []feed {
	return []feed{
		{name: "AI 羊毛资讯", url: "https://zhewen.zhishengco.cn/api/feed?sort=latest", parse: parseAIOffers},
		{name: "赛博鸡蛋", url: "https://jidan.si/rss/expiring.xml", parse: parseExpiringAI},
	}
}

var (
	aiPerk      = regexp.MustCompile(`(?i)免费|赠|免单|限免|试用|折扣|[半一二三四五六七八九0-9.]\s*折|半价|送|返还|翻倍|买一|优惠|领|减免|低至|加倍|[0-9]%\s*off|省\s*[0-9]|补贴|\$0\b|全免|特惠|首月|首年`)
	aiInvalid   = regexp.MustCompile(`已失效|已过期|已结束|已售罄|已领完|售卖账号|合租|代充|代购|拼车|共享账号|已下架|暂停申请|停止发放`)
	aiUnrelated = regexp.MustCompile(`(?i)服务器|\bECS\b|AWS Amplify|开源权重免费下载|Affinity 专业设计|Notion 学生|云工开物|云电脑|永久免费托管|开源免费，本地 GPU`)
	aiCoding    = regexp.MustCompile(`(?i)编程|编码|代码|开源维护|码道|codebuddy|codex|copilot|cursor|kiro|qoder|jetbrains|trae\b|antigravity|coding|codearts|replit|devin|sakana code|open[ -]?hands|\bzed\b|zcode`)
	aiCreative  = regexp.MustCompile(`(?i)视频|绘图|生图|图像|音频|音乐|elevenlabs|runway|midjourney|firefly|kling|可灵|pixverse|figma|meshy|sora|tripo|剪映|splice|comfy|lyria|hy3d|hy image|nano banana`)
	aiAPI       = regexp.MustCompile(`(?i)\bapi\b|推理|算力|token|智能云|模型调用|嵌入|maas|网关|模型池|ai gateway|硅基流动|openrouter|workers ai|zerogpu|百炼`)
	aiAgent     = regexp.MustCompile(`(?i)智能体|agent|助手|workbuddy|skydive|manus|grok bot|qclaw|coze|autoclaw`)
)

func aiCategory(category, title string) string {
	// A headline may mention unrelated models or tools in its subtitle.
	name, _, _ := strings.Cut(title, "：")
	switch {
	case category == "coding" || aiCoding.MatchString(name) && !strings.Contains(name, "API"):
		return "AI 编程"
	case category == "api" || aiAPI.MatchString(name):
		return "AI API"
	case category == "video" || aiCreative.MatchString(name):
		return "AI 创作"
	case aiAgent.MatchString(name):
		return "AI Agent"
	default:
		return "AI 订阅"
	}
}

// Keep manufacturer filters consistent when one source uses product names.
func aiBrand(vendor string) string {
	switch vendor {
	case "Claude", "Anthropic Claude":
		return "Anthropic"
	case "ChatGPT", "OpenAI ChatGPT":
		return "OpenAI"
	case "Grok", "X / xAI":
		return "xAI"
	case "谷歌", "Google Cloud":
		return "Google"
	case "华为云码道":
		return "华为云"
	case "阿里云百炼", "阿里云国际站":
		return "阿里云"
	case "阿里 Qoder":
		return "Qoder"
	case "腾讯 WorkBuddy":
		return "WorkBuddy"
	case "智谱 AI", "智谱 BigModel", "智谱 AutoClaw", "智谱 ZCode", "Z.AI":
		return "智谱"
	case "火山引擎方舟":
		return "火山引擎"
	case "百度智能云", "飞桨 AI Studio":
		return "百度"
	case "科大讯飞星火":
		return "科大讯飞"
	case "Sakana":
		return "Sakana AI"
	case "微软", "Microsoft Azure":
		return "Microsoft"
	}
	return vendor
}

// Separate the offer from a long headline without truncating its terms.
func aiTitle(title string) (string, string) {
	title = strings.Join(strings.Fields(title), " ")
	title = strings.NewReplacer("昨日发布", "", "今日上线", "", "昨日上线", "").Replace(title)
	if i := strings.IndexAny(title, "：，"); i > 0 {
		return title[:i], strings.TrimLeft(title[i:], "：， ")
	}
	if len([]rune(title)) > 46 {
		for _, sep := range []string{" 在 ", "免费至", " 至 "} {
			if name, rest, ok := strings.Cut(title, sep); ok && name != "" {
				return strings.TrimSpace(name), strings.TrimSpace(sep + rest)
			}
		}
	}
	return title, ""
}

func aiPrice(text string) (string, string) {
	price, note, _ := strings.Cut(text, "；")
	if len([]rune(price)) > 48 {
		if i := strings.IndexAny(price, "，：、"); i > 0 {
			return text[:i], strings.TrimLeft(text[i:], "，：、 ")
		}
	}
	return price, note
}

// The feed's "official" label also appears on resale and social posts.
// Match the vendor domain separately before offering any direct link.
var aiDomains = strings.Fields(`
	openai.com chatgpt.com anthropic.com claude.com claude.ai google.com ai.google.dev blog.google
	googleblog.com antigravity.google gemini.google grok.com x.ai perplexity.ai mistral.ai
	deepseek.com cohere.com huggingface.co openrouter.ai vercel.com developers.cloudflare.com
	aws.amazon.com microsoft.com github.blog docs.github.com education.github.com
	cursor.com kiro.dev codebuddy.cn qoder.com trae.ai trae.cn jetbrains.com replit.com
	zed.dev openhands.dev workbuddy.ai manus.im sakana.ai langchain.com notion.com
	adobe.com elevenlabs.io pixverse.ai runway.com runwayml.com klingai.com kling.ai
	midjourney.com tripo3d.ai comfy.org fal.ai splice.com figma.com canva.com
	minimax.io minimax.cn bigmodel.cn z.ai zhipuai.cn moonshot.cn kimi.com
	volcengine.com doubao.com coze.cn coze.com qianwen.com qwen.ai qwenwork.cn
	aliyun.com alibabacloud.com tencent.com huaweicloud.com baidu.com xfyun.cn
	qiniu.com siliconflow.cn sensenova.cn modelscope.cn scnet.cn
`)

func aiOfficialURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	for _, domain := range aiDomains {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			// Keep product selectors and locale only, never referral or campaign IDs.
			q := u.Query()
			for k := range q {
				switch k {
				case "model", "type", "hl", "site_locale":
				default:
					q.Del(k)
				}
			}
			u.RawQuery = q.Encode()
			u.Fragment = ""
			return u.String()
		}
	}
	return ""
}

type aiOffer struct {
	Title, Category, Kind, Vendor, Benefit         string
	AccessNote, Verified, SourceURL, Status        string
	Deadline, DeadlineText, PublishedAt, PromoCode string
	Ongoing                                        bool
	Price                                          struct{ Text string }
	Verification                                   struct {
		NeedsReview    bool
		Invalid        int
		LastVerifiedAt string
	}
}

func parseAIOffers(body []byte, now time.Time) ([]Deal, error) {
	var result struct {
		UpdatedAt string
		Items     []aiOffer
	}
	if err := json.Unmarshal(body, &result); err != nil || len(result.Items) == 0 {
		return nil, errors.New("AI 优惠列表不可用")
	}
	if stamp, err := time.Parse(time.RFC3339, result.UpdatedAt); err != nil || now.Sub(stamp) > 7*24*time.Hour || stamp.After(now.Add(24*time.Hour)) {
		return nil, errors.New("AI 优惠列表更新日期异常")
	}
	var deals []Deal
	seen := make(map[string]bool)
	for _, x := range result.Items {
		if x.Status != "active" || x.Kind != "perk" && x.Kind != "free" || x.Verified != "official" ||
			x.Verification.NeedsReview || x.Verification.Invalid > 0 || x.Category == "news" ||
			x.Vendor == "" || x.Vendor == "比价" || x.Title == "" || !aiPerk.MatchString(x.Title+" "+x.Benefit) ||
			aiInvalid.MatchString(x.Title+" "+x.Benefit+" "+x.DeadlineText) || aiUnrelated.MatchString(x.Title+" "+x.Price.Text) {
			continue
		}
		link := aiOfficialURL(x.SourceURL)
		published, err := time.Parse(time.RFC3339, x.PublishedAt)
		if link == "" || err != nil || published.After(now) {
			continue
		}
		d := Deal{Brand: aiBrand(x.Vendor), URL: link, Code: x.PromoCode, Cat: aiCategory(x.Category, x.Title),
			Region: x.AccessNote, Kind: "限时优惠", Src: "厂商页面"}
		if verified, err := time.Parse(time.RFC3339, x.Verification.LastVerifiedAt); err == nil && !verified.After(now) {
			d.Verified = verified.In(beijing).Format(time.DateOnly)
		}
		if x.Deadline != "" {
			end, err := time.Parse(time.RFC3339, x.Deadline)
			if err != nil || !end.After(now) {
				continue
			}
			end = end.In(beijing)
			d.ExpiresAt = end.Format(time.RFC3339)
			d.Expires = end.Format(time.DateOnly)
			d.Ends = end.Format("2006-01-02 15:04") + " 北京时间截止"
		} else {
			// Without a deadline, bound how long an old post can be carried forward.
			ageLimit := 14 * 24 * time.Hour
			if x.Ongoing && !strings.Contains(x.DeadlineText, "限时") {
				ageLimit = 60 * 24 * time.Hour
				d.Kind = "长期优惠"
				if strings.Contains(x.Title, "免费") || strings.Contains(x.Benefit, "免费") {
					d.Kind = "免费额度"
				}
			}
			if now.Sub(published) > ageLimit {
				continue
			}
			d.Ends = x.DeadlineText
		}
		d.Name, d.Spec = aiTitle(x.Title)
		d.Price, d.Note = aiPrice(x.Price.Text)
		if d.Price == "" {
			d.Price, d.Note = aiPrice(x.Benefit)
		}
		if d.Price == "" || seen[x.Title] {
			continue
		}
		seen[x.Title] = true
		deals = append(deals, d)
	}
	return deals, nil
}

var (
	aiDeadlineTitle = regexp.MustCompile(`^\[(\d{4}-\d{2}-\d{2}) 截止\]\s*(.+)$`)
	aiRSSPath       = regexp.MustCompile(`^/free/[0-9]+-[a-zA-Z0-9-]+/?$`)
	aiRSSBrand      = regexp.MustCompile(`(?i)^(ChatGPT|OpenAI|Claude|Anthropic|Google|谷歌|Grok|Kiro|Devin|GitHub|TRAE|JetBrains|Replit|PixVerse|ElevenLabs|Meshy|Vercel|Pinecone|Replicate|Sakana|LangSmith|WorkBuddy|千问|豆包|腾讯云|腾讯|阿里云|华为云|硅基流动|国家超算互联网|火山引擎)`)
)

// This feed links to the publisher's write-up, not the vendor. Do not
// present its publication time as a verification or link to arbitrary hosts.
func parseExpiringAI(body []byte, now time.Time) ([]Deal, error) {
	var rss struct {
		XMLName xml.Name `xml:"rss"`
		Items   []struct {
			Title       string `xml:"title"`
			Link        string `xml:"link"`
			Description string `xml:"description"`
		} `xml:"channel>item"`
	}
	if err := xml.Unmarshal(body, &rss); err != nil || rss.Items == nil {
		return nil, errors.New("AI 临期列表不可用")
	}
	var deals []Deal
	seen := make(map[string]bool)
	for _, x := range rss.Items {
		m := aiDeadlineTitle.FindStringSubmatch(x.Title)
		if m == nil || aiInvalid.MatchString(x.Title) {
			continue
		}
		day, title := m[1], m[2]
		if _, err := time.Parse(time.DateOnly, day); err != nil || day < now.In(beijing).Format(time.DateOnly) {
			continue
		}
		brand := aiBrand(aiRSSBrand.FindString(title))
		link, err := url.Parse(x.Link)
		if brand == "" || aiUnrelated.MatchString(title) ||
			err != nil || link.Scheme != "https" || link.User != nil || link.Host != "jidan.si" || !aiRSSPath.MatchString(link.Path) {
			continue
		}
		_, benefit, ok := strings.Cut(x.Description, "额度：")
		price, _, _ := strings.Cut(benefit, "。")
		if !ok || price == "" || !aiPerk.MatchString(title+price) || aiInvalid.MatchString(price) || seen[link.Path] {
			continue
		}
		seen[link.Path] = true
		name, _ := aiTitle(title)
		price, note := aiPrice(price)
		deals = append(deals, Deal{Cat: aiCategory("", title), Name: name, Brand: brand, Price: price, Note: note,
			Expires: day, URL: "https://jidan.si" + link.Path, Kind: "待核实", Src: "活动线索"})
	}
	return deals, nil
}

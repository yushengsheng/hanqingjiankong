package blackfriday

import (
	"errors"
	"html"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Restrict extraction to visible copy. Hydration data and inactive scripts
// often retain prices for expired campaigns and other markets.
var vendorMarkup = regexp.MustCompile(`(?is)<!--.*?-->|<script\b.*?</script\s*>|<style\b.*?</style\s*>|<svg\b.*?</svg\s*>|<[^>]*>`)

type vendorOffer struct {
	pattern string
	deal    Deal
}

// A recognized page with no matching offer is a successful withdrawal. An
// unrecognized page (e.g. a challenge page) must not clear the last good data.
func vendor(brand, section, address, identity string, offers ...vendorOffer) feed {
	rules := make([]*regexp.Regexp, len(offers))
	for i, offer := range offers {
		rules[i] = regexp.MustCompile("(?i)" + offer.pattern)
	}
	return feed{
		official: true,
		name:     strings.TrimSpace(brand+" "+section) + "（官方）",
		url:      address,
		parse: func(body []byte, now time.Time) ([]Deal, error) {
			s := html.UnescapeString(vendorMarkup.ReplaceAllString(string(body), " "))
			s = strings.Join(strings.Fields(s), " ")
			if !strings.Contains(s, identity) {
				return nil, errors.New("未识别到厂商活动页面")
			}
			today := now.In(beijing).Format(time.DateOnly)
			var deals []Deal
			for i, rule := range rules {
				d := offers[i].deal
				m := rule.FindStringSubmatchIndex(s)
				if m == nil {
					continue
				}
				if rule.SubexpIndex("until") >= 0 {
					date := string(rule.ExpandString(nil, "$until", s, m))
					end, err := time.Parse("January 2, 2006", date)
					if err != nil {
						continue
					}
					d.Expires = end.Format(time.DateOnly)
				}
				if !active(d, now) {
					continue
				}
				d.Price = string(rule.ExpandString(nil, d.Price, s, m))
				d.Orig = string(rule.ExpandString(nil, d.Orig, s, m))
				d.Brand, d.URL, d.Verified, d.Src = brand, address, today, "厂商官网"
				if d.Ends == "" {
					d.Ends = d.Expires
				}
				deals = append(deals, d)
			}
			return deals, nil
		},
	}
}

// Snapshot reads reuse the same immutable compiled rules as the daily checks.
var vendorFeeds = sync.OnceValue(func() []feed {
	return []feed{
		vendor("Anthropic", "Claude 假日活动", "https://support.claude.com/en/articles/19096155-holiday-2026-usage-promotion", "Holiday 2026 usage promotion",
			vendorOffer{`From December 21, 2026 at 11am PT to January 3, 2027 at 4pm PT, your usage goes twice as far on Pro, Max, Ultra, Team and seat-based Enterprise`,
				Deal{Cat: "AI 订阅", Kind: "限时优惠", Name: "Claude 假日双倍用量", Price: "用量翻倍", Spec: "Pro、Max、Ultra、Team 及按席收费的 Enterprise，含 Claude Code", Note: "个人账户或组织须在美西时间 12 月 21 日 10 点前创建。不含 API、额外点数及部分政教机构。", Expires: "2027-01-04", ExpiresAt: "2027-01-04T08:00:00+08:00", Ends: "2027-01-04 08:00 北京时间"}}),
		vendor("GitHub", "Copilot Fusion", "https://docs.github.com/en/copilot/concepts/models/copilot-fusion", "Copilot Fusion",
			vendorOffer{`through (?P<until>[a-z]+ \d{1,2}, \d{4}), users on paid Copilot plans receive a ([1-9]\d?)% discount on model costs when using Copilot Fusion`,
				Deal{Cat: "AI 编程", Kind: "限时优惠", Name: "GitHub Copilot Fusion 用量优惠", Price: "模型费减 $2%", Note: "仅适用于付费套餐的 Fusion 模型用量，订阅费不变。"}}),
		vendor("Google", "Gemini API", "https://aistudio.google.com/docs/pricing", "Gemini",
			vendorOffer{`Gemini 3\.8 Flash .{0,500}?Standard Feature Free Tier Paid Tier, per 1M tokens in USD Input price Free of charge \$0\.75 through December 31, 2026\. \$1\.50 starting January 1, 2027\. Output price.{0,55}?\$3\.75 through December 31, 2026\. \$7\.50 starting January 1, 2027`,
				Deal{Cat: "AI API", Kind: "限时优惠", Name: "Gemini 3.8 Flash 标准 API", Price: "输入 0.75 / 输出 3.75 美元", Orig: "输入 1.50 / 输出 7.50 美元", Spec: "每百万 Token，按付费标准档计价", Note: "对比价为官网列出的 2027 年 1 月起费率。", Expires: "2026-12-31"}},
			vendorOffer{`Google AI Studio usage is free of charge in all .{0,10}available regions`,
				Deal{Cat: "AI API", Kind: "免费额度", Name: "Google AI Studio 模型试用", Price: "在线免费试用", Region: "支持 Google AI Studio 的地区", Note: "开发环境内试用。调用已开启计费的 API 须另看费率。"}}),
		vendor("ElevenLabs", "", "https://elevenlabs.io/pricing", "ElevenLabs Pricing",
			vendorOffer{`Ends December 29.{0,750}?Starter Billed monthly \$([0-9.]+) first month Then \$([0-9.]+) per month`,
				Deal{Cat: "AI 创作", Kind: "限时优惠", Name: "ElevenLabs Starter", Price: "首月 $1 美元", Orig: "$2 美元/月", Note: "语音生成月付方案，次月恢复常规月费。", Expires: "2026-12-29"}},
			vendorOffer{`Creator (?:Popular )?Billed monthly \$([0-9.]+) first month Then \$([0-9.]+) per month`,
				Deal{Cat: "AI 创作", Kind: "长期优惠", Name: "ElevenLabs Creator", Price: "首月 $1 美元", Orig: "$2 美元/月", Note: "只减首月，续费恢复原价。以当地结账资格为准。"}}),
		vendor("火山引擎", "方舟", "https://www.volcengine.com/activity/ark", "火山方舟大模型特惠活动",
			vendorOffer{`([0-9]+)元抢([0-9]+)万Tokens，限量抢购.{0,150}?新客独享优惠，每日限量.{0,100}?豆包大模型2\.1`,
				Deal{Cat: "AI API", Kind: "限时优惠", Name: "火山方舟 豆包大模型 2.1", Price: "$1 元约 $2 万 Token", Spec: "新客每日限量抢购", Note: "递减包按实际模型消耗抵扣。报价和余量以下单页为准。", Ends: "每日售完即止"}},
			vendorOffer{`DeepSeek-V4\.1-Flash月包.{0,50}?DeepSeek V4\.1 Flash ([0-9.]+)折抵扣 限购1次`,
				Deal{Cat: "AI API", Kind: "限时优惠", Name: "火山方舟 DeepSeek V4.1 Flash 月包", Price: "$1 折抵扣", Note: "新老用户限购一次。仅指定模型按量费用享折扣，其他模型按原价抵扣。"}}),
		vendor("OpenAI", "教师版", "https://help.openai.com/en/articles/12844995-chatgpt-for-teachers", "ChatGPT for Teachers",
			vendorOffer{`ChatGPT for Teachers is free through June 2028 for verified U\.S\. K[–-]12 educators`,
				Deal{Cat: "AI 订阅", Kind: "限时优惠", Name: "ChatGPT for Teachers", Price: "教师工作区免费", Region: "美国", Note: "面向通过验证的美国中小学教职人员。", Expires: "2028-06-30"}}),
		vendor("OpenAI", "公益组织", "https://help.openai.com/en/articles/9359041-openai-for-nonprofits", "OpenAI for Nonprofits",
			vendorOffer{`ChatGPT Business Standard seats for \$([0-9.]+) per user per month when billed annually or \$([0-9.]+) per user per month when billed monthly`,
				Deal{Cat: "AI 订阅", Kind: "长期优惠", Name: "ChatGPT Business 公益价", Price: "年付折合 $1 美元/月", Orig: "月付 $2 美元/月", Note: "每个标准席位的价格。限通过非营利组织资格验证的机构。"}}),
		vendor("Anthropic", "Claude", "https://claude.com/pricing", "Claude by Anthropic",
			vendorOffer{`Pro .{0,50}?\$[0-9.]+ Per month with annual subscription discount \( ?\$([0-9.]+) billed up front\)\. \$([0-9.]+) if billed monthly`,
				Deal{Cat: "AI 订阅", Kind: "长期优惠", Name: "Claude Pro 年付", Price: "$1 美元/年", Orig: "月付 $2 美元/月", Note: "年付需要一次缴清，当地税费可能另计。"}}),
		vendor("GitHub", "学生版", "https://docs.github.com/en/copilot/how-tos/copilot-on-github/set-up-copilot/enable-copilot/set-up-for-students", "Copilot Student",
			vendorOffer{`Verified students on GitHub Education get free access to Copilot`,
				Deal{Cat: "AI 编程", Kind: "长期优惠", Name: "GitHub Copilot 学生版免费", Price: "学生免费使用", Note: "须通过 GitHub Education 的学生身份验证。用量以学生方案为准。"}}),
		vendor("Lovable", "", "https://lovable.dev/students", "Lovable Pro",
			vendorOffer{`Student discount Get ([1-9]\d?)% off the Pro plan with 100 credits per month, billed monthly, for up to 12 months`,
				Deal{Cat: "AI 编程", Kind: "长期优惠", Name: "Lovable Pro 学生优惠", Price: "月费减 $1%", Spec: "每月 100 点的 Pro 月付档，最长 12 个月", Note: "需验证学校邮箱。"}}),
		vendor("Replit", "", "https://replit.com/pricing", "Replit",
			vendorOffer{`Core \$([0-9.]+) \$([0-9.]+) / month, billed annually`,
				Deal{Cat: "AI 编程", Kind: "长期优惠", Name: "Replit Core 年付", Price: "折合 $2 美元/月", Orig: "月付 $1 美元/月", Note: "按年一次付清。超出套餐内的模型用量另计。"}}),
		vendor("阿里云", "百炼", "https://help.aliyun.com/zh/model-studio/new-free-quota", "新人免费额度",
			vendorOffer{`首次开通阿里云百炼.{0,30}新人专属免费额度.{0,260}免费额度的有效期为 (\d+) 天`,
				Deal{Cat: "AI API", Kind: "免费额度", Name: "阿里云百炼新人额度", Price: "$1 天免费额度", Region: "华北 2（北京）", Note: "须实名认证，额度因模型而异。用尽后默认按量收费，可提前开启「免费额度用完即停」。"}}),
		vendor("百度", "千帆", "https://ai.baidu.com/ai-doc/AppBuilder/qlq7sdj9z", "千帆AppBuilder",
			vendorOffer{`工作台为每个新用户提供([0-9]+)万tokens、有效期([0-9]+)个月的免费资源`,
				Deal{Cat: "AI Agent", Kind: "免费额度", Name: "千帆 AppBuilder 新人资源", Price: "$1 万 Token，$2 个月有效", Note: "用于应用工作台，额度耗尽后需购买模型服务。"}}),
		vendor("硅基流动", "", "https://docs.siliconflow.cn/docs/userguide/faqs/rate-limit-and-upgradation", "免费模型",
			vendorOffer{`实名认证 ?后使用全部的免费模型。 免费模型调用免费`,
				Deal{Cat: "AI API", Kind: "免费额度", Name: "硅基流动免费模型", Price: "指定模型免费", Note: "实名后可访问全部免费模型。各模型的请求速率限制不同。"}}),
		vendor("OpenRouter", "", "https://openrouter.ai/collections/free-models", "Free AI Models on OpenRouter",
			vendorOffer{`Free variants.{0,60}?capped at ([0-9,]+) requests per minute and ([0-9,]+) requests per day`,
				Deal{Cat: "AI API", Kind: "免费额度", Name: "OpenRouter 免费模型调用", Price: "基础额度 $2 次/日", Spec: "每分钟最多 $1 次", Note: "适用于带 :free 后缀的模型，额度由多个模型共享。"}}),
		vendor("Cloudflare", "Workers AI", "https://developers.cloudflare.com/workers-ai/platform/pricing/", "Workers AI",
			vendorOffer{`our free allocation allows anyone to use a total of ([0-9,]+) Neurons per day at no charge`,
				Deal{Cat: "AI API", Kind: "免费额度", Name: "Cloudflare Workers AI 推理", Price: "$1 Neurons/日", Note: "各模型消耗的算力不同，部分模型仅向付费计划开放。"}}),
		vendor("Tavily", "", "https://www.tavily.com/pricing", "Tavily Pricing",
			vendorOffer{`Researcher Free / month .{0,40}?([0-9,]+) API credits / month No credit card required`,
				Deal{Cat: "AI Agent", Kind: "免费额度", Name: "Tavily 智能体搜索", Price: "每月 $1 点", Note: "Researcher 免费档，无需绑定信用卡。不同查询消耗点数不同。"}}),
		vendor("Firecrawl", "", "https://www.firecrawl.dev/pricing", "Firecrawl",
			vendorOffer{`Free tier ([0-9,]+) credits every month, refreshed monthly, no credit card required`,
				Deal{Cat: "AI Agent", Kind: "免费额度", Name: "Firecrawl 网页检索与提取", Price: "每月 $1 点", Note: "无需信用卡。检索和网页提取共用额度。"}}),
		vendor("Runway", "", "https://runway.com/pricing", "Runway Pricing",
			vendorOffer{`Free plan includes a one-time deposit of ([0-9,]+) credits that doesn.t expire`,
				Deal{Cat: "AI 创作", Kind: "免费额度", Name: "Runway 视频创作试用", Price: "一次性 $1 点", Note: "免费版点数不过期，用完不会按月补充。"}}),
		vendor("Suno", "", "https://suno.com/pricing", "Suno",
			vendorOffer{`Free forever.{0,90}?Included (\d+) (?:song )?credits per day.{0,190}?No commercial rights`,
				Deal{Cat: "AI 创作", Kind: "免费额度", Name: "Suno 音乐生成", Price: "每天 $1 点", Note: "免费方案生成的歌曲不含商用权利。"}}),
	}
})

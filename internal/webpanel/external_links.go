package webpanel

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"unicode"
)

type externalLink struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

type externalLinks struct {
	Revision string         `json:"revision"`
	Items    []externalLink `json:"items"`
}

func (links *externalLinks) normalize() error {
	if links.Items == nil {
		return errors.New("请提交链接列表")
	}
	for i := range links.Items {
		link := &links.Items[i]
		link.Name = strings.TrimSpace(link.Name)
		link.URL = strings.TrimSpace(link.URL)
		if link.Name == "" {
			return errors.New("请输入链接名称")
		}
		u, err := url.Parse(link.URL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil ||
			strings.Contains(link.URL, "\\") || strings.IndexFunc(link.URL, unicode.IsSpace) >= 0 {
			return errors.New("请输入完整的 HTTP 或 HTTPS 网址，不能包含登录信息")
		}
		if port := u.Port(); port != "" {
			if _, err := strconv.ParseUint(port, 10, 16); err != nil {
				return errors.New("网址端口无效")
			}
		}
	}
	return nil
}

// A missing file is an empty menu. A damaged file must never be overwritten as one.
func (p *Panel) loadExternalLinks() *externalLinks {
	data, err := readManagedFile(p.opt.StatePath + ".links.json")
	if errors.Is(err, os.ErrNotExist) {
		data = []byte("[]")
	} else if err != nil {
		return nil
	}
	var links externalLinks
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(&links.Items) != nil || d.Decode(new(any)) != io.EOF || links.normalize() != nil {
		return nil
	}
	links.Revision = revisionOf(data, nil)
	return &links
}

func (p *Panel) saveExternalLinks(w http.ResponseWriter, r *http.Request) {
	var links externalLinks
	if err := decodeStrict(w, r, &links); err != nil {
		reject(w, 400, err.Error())
		return
	}
	if err := links.normalize(); err != nil {
		reject(w, 400, err.Error())
		return
	}
	current := p.loadExternalLinks()
	if current == nil {
		reject(w, 500, "无法读取已保存的链接，未覆盖原文件")
		return
	}
	if current.Revision != links.Revision {
		reject(w, 409, "链接已被修改，请刷新后再保存")
		return
	}
	data, _ := json.Marshal(links.Items)
	if len(data) > maxManagedStateBytes {
		reject(w, 400, "链接列表过大")
		return
	}
	if err := atomicWrite(p.opt.StatePath+".links.json", data); err != nil {
		reject(w, 500, "链接保存失败，请检查数据目录")
		return
	}
	links.Revision = revisionOf(data, nil)
	reply(w, 200, links)
}

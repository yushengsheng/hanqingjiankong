package webpanel

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

const maxJSONBodyBytes = 128 << 10

func isJSONRequest(r *http.Request) bool {
	mediaType, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";")
	return mediaType == "application/json"
}

func decode(w http.ResponseWriter, r *http.Request, v any) error {
	if !isJSONRequest(r) {
		return errors.New("需要 JSON 请求")
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return errors.New("请求格式无效或过大")
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return errors.New("请求只能包含一个 JSON 对象")
	}
	return nil
}

// Reject null and duplicate object keys before typed decoding: encoding/json
// otherwise silently turns null strings into empty credentials or reuses last keys.
func decodeStrict(w http.ResponseWriter, r *http.Request, target any) error {
	var raw json.RawMessage
	if err := decode(w, r, &raw); err != nil {
		return err
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	var scan func() error
	scan = func() error {
		token, err := d.Token()
		if err != nil {
			return err
		}
		if token == nil {
			return errors.New("null is not permitted")
		}
		if delim, ok := token.(json.Delim); ok {
			if delim == '{' {
				seen := map[string]bool{}
				for d.More() {
					key, err := d.Token()
					if err != nil {
						return err
					}
					name, ok := key.(string)
					if !ok || seen[name] {
						return errors.New("duplicate key")
					}
					seen[name] = true
					if err = scan(); err != nil {
						return err
					}
				}
			} else if delim == '[' {
				for d.More() {
					if err = scan(); err != nil {
						return err
					}
				}
			} else {
				return errors.New("invalid delimiter")
			}
			_, err = d.Token()
			return err
		}
		return nil
	}
	if err := scan(); err != nil {
		return errors.New("请求格式无效：不允许空值或重复字段")
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(target); err != nil {
		return errors.New("请求格式无效或包含未知字段")
	}
	return nil
}

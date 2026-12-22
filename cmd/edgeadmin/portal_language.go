package main

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

type portalLocale string

const (
	languageChinese      portalLocale = "zh-CN"
	languageEnglish      portalLocale = "en"
	portalLanguageCookie              = "raytone_lang"
)

var supportedLanguage = regexp.MustCompile("(?i)^(en|zh)(?:-[a-z0-9]{1,8})*$")

func portalLanguage(r *http.Request) portalLocale {
	if cookie, err := r.Cookie(portalLanguageCookie); err == nil {
		switch lang := portalLocale(cookie.Value); lang {
		case languageEnglish, languageChinese:
			return lang
		}
	}
	lang, best := languageChinese, 0.0
	for _, header := range r.Header.Values("Accept-Language") {
		for entry := range strings.SplitSeq(header, ",") {
			tag, params, hasParams := strings.Cut(entry, ";")
			tag = strings.TrimSpace(tag)
			if !supportedLanguage.MatchString(tag) {
				continue
			}
			weight := 1.0
			if hasParams {
				key, value, found := strings.Cut(params, "=")
				if !found || !strings.EqualFold(strings.TrimSpace(key), "q") {
					continue
				}
				q, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
				if err != nil {
					continue
				}
				weight = q
			}
			if weight > best && weight <= 1 {
				best = weight
				lang = languageChinese
				if strings.EqualFold(tag[:2], "en") {
					lang = languageEnglish
				}
			}
		}
	}
	return lang
}

func (l portalLocale) English() bool { return l == languageEnglish }

func (l portalLocale) Lang() string { return l.T(string(languageChinese), string(languageEnglish)) }

func (l portalLocale) T(zh, en string) string {
	if l.English() {
		return en
	}
	return zh
}

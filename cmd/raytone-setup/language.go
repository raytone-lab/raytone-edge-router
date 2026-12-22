package main

import (
	"fmt"
	"strings"
)

type language string

const (
	chinese language = "zh-CN"
	english language = "en"
)

var systemLanguages []string

func terminalLanguage(getenv func(string) string, preferred []string) language {
	for _, key := range []string{"RAYTONE_SETUP_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		if tag := getenv(key); tag != "" {
			preferred = []string{tag}
			break
		}
	}
	for _, tag := range preferred {
		base, _, _ := strings.Cut(tag, ".")
		base, _, _ = strings.Cut(strings.ReplaceAll(base, "_", "-"), "-")
		switch strings.ToLower(base) {
		case "en":
			return english
		case "zh":
			return chinese
		}
	}
	return chinese
}

func (l language) text(zh, en string) string {
	if l == english {
		return en
	}
	return zh
}

type setupError struct {
	zh, en string
	cause  error
}

func issue(zh, en string) error { return &setupError{zh, en, nil} }

func wrapIssue(zh, en string, err error) error {
	return &setupError{zh + err.Error(), en + english.describe(err), err}
}

func (e *setupError) Error() string { return e.zh }
func (e *setupError) Unwrap() error { return e.cause }

func (l language) describe(err error) string {
	if err == nil {
		return ""
	}
	if l == english {
		switch e := err.(type) {
		case *setupError:
			return e.en
		case interface{ Unwrap() []error }:
			var messages []string
			for _, part := range e.Unwrap() {
				messages = append(messages, l.describe(part))
			}
			return strings.Join(messages, "\n")
		}
	}
	return err.Error()
}

func (l language) files(count int) string {
	if count == 1 {
		return l.text("1 个文件", "1 file")
	}
	return fmt.Sprintf(l.text("%d 个文件", "%d files"), count)
}

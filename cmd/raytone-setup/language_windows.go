package main

import "golang.org/x/sys/windows"

func init() {
	systemLanguages, _ = windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
}

package main

import (
	"os/exec"
	"strings"

	"github.com/wailsapp/wails/v2/pkg/options"
)

// 画面の背景(style.css の --ui-background と同じ色)。起動して画面が描かれるまでのあいだ、
// ウィンドウにはこの色が見えるので、OS の外観に合わせて選ぶ。
var (
	windowLight = options.RGBA{R: 255, G: 255, B: 255, A: 255}
	windowDark  = options.RGBA{R: 10, G: 10, B: 10, A: 255}
)

// systemIsDark は OS がいまダークの外観かどうかを返します。「自動」のときも、いまの外観が入っています。
func systemIsDark() bool {
	out, err := exec.Command("defaults", "read", "-g", "AppleInterfaceStyle").Output()
	return err == nil && isDarkStyle(string(out))
}

func isDarkStyle(s string) bool { return strings.EqualFold(strings.TrimSpace(s), "dark") }

func windowBackground(dark bool) *options.RGBA {
	if dark {
		c := windowDark
		return &c
	}
	c := windowLight
	return &c
}

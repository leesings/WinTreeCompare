package main

import (
	"log"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"wintreecompare/internal/ntfs"
)

func main() {
	if !ntfs.IsElevated() && relaunchElevated() {
		return
	}
	app := newApp(NewService())
	set := loadSettings()
	app.lang = langIndexOf(set.Lang)
	app.theme = themeIndexOf(set.Theme)
	app.blockSystemDelete = set.BlockSystemDelete
	mygo.Theme.SetSource(themeSourceOf(app.theme))

	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:     "WinTreeCompare",
			Width:     1320,
			Height:    860,
			MinWidth:  1120,
			MinHeight: 620,
			StateKey:  "main",
			Content:   ui.View(app.view),
		})
		app.start(win)
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

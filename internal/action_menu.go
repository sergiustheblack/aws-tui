package internal

import (
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// menuItem is an entry of an action menu: a shortcut key and what it does.
type menuItem struct {
	Key    rune
	Label  string
	Action func()
}

// showMenu pops up a list of actions for views that have more of them than
// fit in the header. An item runs on Enter or its key; Esc closes the menu.
func (a *Application) showMenu(title string, items []menuItem) {
	list := tview.NewList().ShowSecondaryText(false)
	list.SetBorder(true).SetTitle(" " + title + " ")
	list.SetSelectedStyle(buttonActivatedStyle)
	list.SetShortcutColor(tcell.ColorPink)
	width := len(title) + 4
	for _, item := range items {
		item := item
		list.AddItem(tview.Escape(item.Label), "", item.Key, func() {
			a.pages.RemovePage("menu")
			a.app.SetFocus(a.pages)
			item.Action()
		})
		width = max(width, len(item.Label)+8)
	}

	centered := tview.NewGrid().
		SetColumns(0, width, 0).
		SetRows(0, len(items)+2, 0).
		AddItem(list, 1, 1, 1, 1, 0, 0, true)
	a.pages.AddPage("menu", centered, true, true)
	a.app.SetFocus(list)
}

// showMessage shows text in a dialog closed with Enter or Esc.
func (a *Application) showMessage(text string) {
	modal := tview.NewModal().
		SetText(text).
		AddButtons([]string{"OK"}).
		SetButtonStyle(buttonStyle).
		SetButtonActivatedStyle(buttonActivatedStyle).
		SetDoneFunc(func(_ int, _ string) {
			a.pages.RemovePage("message")
			a.app.SetFocus(a.pages)
		})
	modal.SetBackgroundColor(tcell.ColorDefault)
	a.pages.AddPage("message", modal, false, true)
	a.app.SetFocus(modal)
}

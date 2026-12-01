package internal

import (
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// Button styles that show the focused button the same way in light and dark
// terminals. tview's defaults depend on the palette, and with some themes the
// unfocused button looks like the selected one.
var (
	buttonStyle          = tcell.StyleDefault
	buttonActivatedStyle = tcell.StyleDefault.Reverse(true).Bold(true)
)

// confirmAction is a button of the confirmation dialog.
type confirmAction struct {
	Label string
	Run   func() error
}

// confirm asks the user to pick one of actions or cancel. Cancel is the first
// and default button, so a stray Enter does nothing. done is called after the
// picked action succeeded; errors are shown instead.
func (a *Application) confirm(text string, actions []confirmAction, done func()) {
	labels := []string{"Cancel"}
	for _, action := range actions {
		labels = append(labels, action.Label)
	}
	modal := tview.NewModal().
		SetText(text + "\n\nTab/←/→ choose, Enter confirm, Esc cancel").
		AddButtons(labels).
		SetButtonStyle(buttonStyle).
		SetButtonActivatedStyle(buttonActivatedStyle).
		SetDoneFunc(func(index int, _ string) {
			a.pages.RemovePage("confirm")
			a.app.SetFocus(a.pages)
			if index < 1 || index > len(actions) {
				return
			}
			if err := actions[index-1].Run(); err != nil {
				a.ShowError(err)
				return
			}
			done()
		})
	modal.SetBackgroundColor(tcell.ColorDefault)
	a.pages.AddPage("confirm", modal, false, true)
	a.app.SetFocus(modal)
}

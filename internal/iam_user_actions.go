package internal

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/bporter816/aws-tui/internal/model"
	"github.com/bporter816/aws-tui/internal/repo"
	"github.com/rivo/tview"
)

// showUserMenu shows what can be done to an IAM user. It looks up the user's
// console access first, so the menu offers only what applies.
func (a *Application) showUserMenu(r *repo.IAM, v model.IAMUser, done func()) {
	userName := aws.ToString(v.UserName)
	profile, err := r.GetLoginProfile(a.ctx, userName)
	if err != nil {
		a.ShowError(err)
		return
	}
	hasProfile := profile != nil
	resetRequired := hasProfile && profile.PasswordResetRequired

	var items []menuItem
	status := "console access disabled"
	if hasProfile {
		status = "console access enabled"
		if resetRequired {
			status += ", password reset required"
		}
		items = append(items, menuItem{'p', "Change console password…", func() { a.showPasswordForm(r, userName, true, done) }})
		if resetRequired {
			items = append(items, menuItem{'r', "Don't require password reset", func() { a.setPasswordReset(r, userName, false, done) }})
		} else {
			items = append(items, menuItem{'r', "Require password reset at next sign-in", func() { a.setPasswordReset(r, userName, true, done) }})
		}
		items = append(items, menuItem{'c', "Disable console access", func() { a.disableConsoleAccess(r, userName, done) }})
	} else {
		items = append(items, menuItem{'p', "Enable console access (set password)…", func() { a.showPasswordForm(r, userName, false, done) }})
	}
	items = append(items, menuItem{'D', "Delete user…", func() { a.deleteUser(r, v, done) }})
	a.showMenu(userName+": "+status, items)
}

func (a *Application) setPasswordReset(r *repo.IAM, userName string, required bool, done func()) {
	text := "Require " + userName + " to choose a new password at the next console sign-in?"
	label := "Require"
	if !required {
		text = "Stop requiring " + userName + " to choose a new password at the next console sign-in?"
		label = "Don't require"
	}
	a.confirm(tview.Escape(text), []confirmAction{{
		Label: label,
		Run:   func() error { return r.SetPasswordResetRequired(a.ctx, userName, required) },
	}}, done)
}

func (a *Application) disableConsoleAccess(r *repo.IAM, userName string, done func()) {
	a.confirm("Disable console access for "+tview.Escape(userName)+"?\nTheir password is deleted; access keys keep working.", []confirmAction{{
		Label: "Disable",
		Run:   func() error { return r.DisableConsoleAccess(a.ctx, userName) },
	}}, done)
}

// maxListedDependencies limits how many dependencies the delete dialog lists.
const maxListedDependencies = 15

// deleteUserText warns what deleting the user removes along with it.
func deleteUserText(d repo.IAMUserDependencies) string {
	lines := []string{"Delete IAM user " + d.UserName + "?", "This cannot be undone."}
	deps := d.Describe()
	if len(deps) > 0 {
		lines = append(lines, "", "Also removed:")
		for i, dep := range deps {
			if i == maxListedDependencies {
				lines = append(lines, fmt.Sprintf("…and %v more", len(deps)-i))
				break
			}
			lines = append(lines, dep)
		}
	}
	return strings.Join(lines, "\n")
}

// deleteUser deletes the user with everything IAM requires to be removed
// first (password, keys, MFA devices, policies, group memberships), like the
// console does. The confirmation lists all of it.
func (a *Application) deleteUser(r *repo.IAM, v model.IAMUser, done func()) {
	d, err := r.GetUserDependencies(a.ctx, aws.ToString(v.UserName))
	if err != nil {
		a.ShowError(err)
		return
	}
	a.confirm(tview.Escape(deleteUserText(d)), []confirmAction{{
		Label: "Delete",
		Run:   func() error { return r.DeleteUser(a.ctx, d) },
	}}, done)
}

const (
	passwordLength  = 20
	passwordLower   = "abcdefghijkmnopqrstuvwxyz"
	passwordUpper   = "ABCDEFGHJKLMNPQRSTUVWXYZ"
	passwordDigits  = "23456789"
	passwordSymbols = "!@#$%^&*()_+-="
)

// generatePassword returns a random password with characters of every kind,
// so it passes any account password policy of up to passwordLength chars.
func generatePassword() (string, error) {
	pick := func(set string) (byte, error) {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(set))))
		if err != nil {
			return 0, err
		}
		return set[n.Int64()], nil
	}
	sets := []string{passwordLower, passwordUpper, passwordDigits, passwordSymbols}
	all := strings.Join(sets, "")
	pw := make([]byte, passwordLength)
	for i := range pw {
		set := all
		if i < len(sets) {
			set = sets[i]
		}
		c, err := pick(set)
		if err != nil {
			return "", err
		}
		pw[i] = c
	}
	// shuffle so the guaranteed kinds are not always first
	for i := len(pw) - 1; i > 0; i-- {
		j, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return "", err
		}
		pw[i], pw[j.Int64()] = pw[j.Int64()], pw[i]
	}
	return string(pw), nil
}

// showPasswordForm sets the user's console password; for a user without one
// it enables console access. Generate fills in a random password and shows
// it, so it can be passed on to the user.
func (a *Application) showPasswordForm(r *repo.IAM, userName string, hasProfile bool, done func()) {
	closeForm := func() {
		a.pages.RemovePage("form")
		a.app.SetFocus(a.pages)
	}
	title := " Enable console access for " + userName + " "
	if hasProfile {
		title = " Change console password of " + userName + " "
	}
	form := tview.NewForm()
	form.SetBorder(true).SetTitle(tview.Escape(title))
	form.SetButtonStyle(buttonStyle).SetButtonActivatedStyle(buttonActivatedStyle)
	form.AddPasswordField("Password", "", 30, '*', nil)
	form.AddPasswordField("Confirm", "", 30, '*', nil)
	form.AddCheckbox("Require reset at next sign-in", true, nil)
	password := form.GetFormItemByLabel("Password").(*tview.InputField)
	confirmField := form.GetFormItemByLabel("Confirm").(*tview.InputField)

	generated := false
	form.AddButton("Save", func() {
		pw := password.GetText()
		if pw == "" {
			a.ShowError(errors.New("enter a password or press Generate"))
			return
		}
		if pw != confirmField.GetText() {
			a.ShowError(errors.New("passwords don't match"))
			return
		}
		reset := form.GetFormItemByLabel("Require reset at next sign-in").(*tview.Checkbox).IsChecked()
		text := "Set the console password of " + userName + "?"
		if !hasProfile {
			text = "Enable console access for " + userName + " with this password?"
		}
		if reset {
			text += "\nThey will have to choose a new one at the next sign-in."
		}
		a.confirm(tview.Escape(text), []confirmAction{{
			Label: "Save",
			Run:   func() error { return r.SetPassword(a.ctx, userName, pw, reset, hasProfile) },
		}}, func() {
			closeForm()
			done()
			if generated {
				a.showMessage(tview.Escape("Console password of " + userName + ":\n\n" + pw + "\n\nIt is not shown again."))
			}
		})
	})
	form.AddButton("Generate", func() {
		pw, err := generatePassword()
		if err != nil {
			a.ShowError(err)
			return
		}
		generated = true
		// Confirm first, so the changed func sees both match
		confirmField.SetMaskCharacter(0).SetText(pw)
		password.SetMaskCharacter(0).SetText(pw)
	})
	form.AddButton("Cancel", closeForm)
	// typing over a generated password hides it again
	password.SetChangedFunc(func(text string) {
		if generated && text != confirmField.GetText() {
			generated = false
			password.SetMaskCharacter('*')
			confirmField.SetMaskCharacter('*').SetText("")
		}
	})

	centered := tview.NewGrid().
		SetColumns(0, max(70, len(title)+4), 0).
		SetRows(0, 11, 0).
		AddItem(form, 1, 1, 1, 1, 0, 0, true)
	a.pages.AddPage("form", centered, true, true)
	a.app.SetFocus(form)
}

package internal

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	ec2Types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/bporter816/aws-tui/internal/model"
	"github.com/bporter816/aws-tui/internal/repo"
	"github.com/rivo/tview"
)

// describeKeyPair names a key pair for confirmation dialogs: "name (id)".
func describeKeyPair(v model.EC2KeyPair) string {
	name, id := aws.ToString(v.KeyName), aws.ToString(v.KeyPairId)
	if name == "" {
		return id
	}
	return fmt.Sprintf("%v (%v)", name, id)
}

// expandHome replaces a leading "~/" with the user's home directory.
func expandHome(path string) (string, error) {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, strings.TrimPrefix(path, "~")), nil
}

// defaultKeyFile is where the private key of a new key pair is saved unless
// the user picks another file.
func defaultKeyFile(name string, format ec2Types.KeyFormat) string {
	name = strings.NewReplacer("/", "_", "\\", "_").Replace(name)
	if name == "" {
		name = "key"
	}
	return "~/.ssh/" + name + "." + string(format)
}

// createKeyFile creates the file for a private key, readable only by the
// user. It refuses to overwrite an existing file, so it is called before the
// key pair is created: a key AWS shows only once must have a place to go.
func createKeyFile(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return nil, fmt.Errorf("%v already exists, pick another file", path)
	}
	return f, err
}

var (
	keyTypes       = []ec2Types.KeyType{ec2Types.KeyTypeRsa, ec2Types.KeyTypeEd25519}
	keyTypeLabels  = []string{"RSA", "ED25519"}
	keyFormats     = []ec2Types.KeyFormat{ec2Types.KeyFormatPem, ec2Types.KeyFormatPpk}
	keyFormatLabel = []string{".pem (OpenSSH)", ".ppk (PuTTY)"}
)

// createKeyPair creates the key pair, saving its private key to path. If
// the key can't be written once the key pair exists, the key is returned
// with the error, so it can still be shown to the user.
func (a *Application) createKeyPair(r *repo.EC2, name string, keyType ec2Types.KeyType, format ec2Types.KeyFormat, path string) (material string, saveErr error, err error) {
	f, err := createKeyFile(path)
	if err != nil {
		return "", nil, err
	}
	material, err = r.CreateKeyPair(a.ctx, name, keyType, format)
	if err == nil && material == "" {
		saveErr = errors.New("AWS returned no private key")
	}
	if err == nil && saveErr == nil {
		_, saveErr = f.WriteString(material)
	}
	if closeErr := f.Close(); saveErr == nil {
		saveErr = closeErr
	}
	if err != nil || saveErr != nil {
		os.Remove(path)
	}
	return material, saveErr, err
}

// showCreateKeyPairForm creates a key pair and saves its private key to a
// file, as AWS returns it only once.
func (a *Application) showCreateKeyPairForm(r *repo.EC2, done func()) {
	closeForm := func() {
		a.pages.RemovePage("form")
		a.app.SetFocus(a.pages)
	}
	form := tview.NewForm()
	form.SetBorder(true).SetTitle(" Create key pair ")
	form.SetButtonStyle(buttonStyle).SetButtonActivatedStyle(buttonActivatedStyle)
	form.AddInputField("Name", "", 40, nil, nil)
	form.AddDropDown("Type", keyTypeLabels, 0, nil)
	form.AddDropDown("Format", keyFormatLabel, 0, nil)
	form.AddInputField("Save private key to", defaultKeyFile("", keyFormats[0]), 40, nil, nil)
	nameField := form.GetFormItemByLabel("Name").(*tview.InputField)
	typeField := form.GetFormItemByLabel("Type").(*tview.DropDown)
	formatField := form.GetFormItemByLabel("Format").(*tview.DropDown)
	pathField := form.GetFormItemByLabel("Save private key to").(*tview.InputField)

	// the file follows the name and format until the user edits it
	pathEdited, updating := false, false
	updatePath := func() {
		if pathEdited {
			return
		}
		index, _ := formatField.GetCurrentOption()
		updating = true
		pathField.SetText(defaultKeyFile(strings.TrimSpace(nameField.GetText()), keyFormats[max(index, 0)]))
		updating = false
	}
	pathField.SetChangedFunc(func(string) {
		if !updating {
			pathEdited = true
		}
	})
	nameField.SetChangedFunc(func(string) { updatePath() })
	formatField.SetSelectedFunc(func(string, int) { updatePath() })

	form.AddButton("Create", func() {
		name := strings.TrimSpace(nameField.GetText())
		typeIndex, _ := typeField.GetCurrentOption()
		formatIndex, _ := formatField.GetCurrentOption()
		path, err := expandHome(strings.TrimSpace(pathField.GetText()))
		if err != nil {
			a.ShowError(err)
			return
		}
		if name == "" || path == "" || typeIndex < 0 || formatIndex < 0 {
			a.ShowError(errors.New("enter a name and a file for the private key"))
			return
		}
		if _, err := os.Stat(path); err == nil {
			a.ShowError(fmt.Errorf("%v already exists, pick another file", path))
			return
		}
		keyType, format := keyTypes[typeIndex], keyFormats[formatIndex]
		var material string
		var saveErr error
		text := fmt.Sprintf("Create %v key pair %v?\nThe private key is saved to %v.", keyTypeLabels[typeIndex], name, path)
		a.confirm(tview.Escape(text), []confirmAction{{
			Label: "Create",
			Run: func() error {
				var err error
				material, saveErr, err = a.createKeyPair(r, name, keyType, format, path)
				return err
			},
		}}, func() {
			closeForm()
			done()
			if saveErr != nil {
				a.showMessage(tview.Escape(fmt.Sprintf("Key pair %v was created, but its private key could not be saved to %v: %v\n\n%v\nIt is not shown again.", name, path, saveErr, material)))
				return
			}
			a.showMessage(tview.Escape("Private key of " + name + " saved to " + path))
		})
	})
	form.AddButton("Cancel", closeForm)

	centered := tview.NewGrid().
		SetColumns(0, 70, 0).
		SetRows(0, 13, 0).
		AddItem(form, 1, 1, 1, 1, 0, 0, true)
	a.pages.AddPage("form", centered, true, true)
	a.app.SetFocus(form)
}

// publicKeyPrefixes start a public key typed or pasted into the import form
// rather than the name of a file holding it.
var publicKeyPrefixes = []string{"ssh-", "ecdsa-", "sk-", "---- BEGIN"}

// readPublicKey returns the public key given in the import form: the key
// itself or the file it is in.
func readPublicKey(input string) ([]byte, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return nil, errors.New("enter a public key or the file it is in")
	}
	for _, p := range publicKeyPrefixes {
		if strings.HasPrefix(input, p) {
			return []byte(input), nil
		}
	}
	path, err := expandHome(input)
	if err != nil {
		return nil, err
	}
	key, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	key = []byte(strings.TrimSpace(string(key)))
	if len(key) == 0 {
		return nil, fmt.Errorf("%v is empty", path)
	}
	return key, nil
}

// summarizePublicKey shortens a public key for the confirmation dialog.
func summarizePublicKey(key []byte) string {
	fields := strings.Fields(string(key))
	if len(fields) >= 2 && !strings.HasPrefix(fields[0], "----") {
		s := fields[0]
		if len(fields) > 2 {
			s += " " + strings.Join(fields[2:], " ")
		}
		return s
	}
	if s := string(key); len(s) > 60 {
		return s[:60] + "…"
	}
	return string(key)
}

// showImportKeyPairForm adds a key pair from an existing public key.
func (a *Application) showImportKeyPairForm(r *repo.EC2, done func()) {
	closeForm := func() {
		a.pages.RemovePage("form")
		a.app.SetFocus(a.pages)
	}
	form := tview.NewForm()
	form.SetBorder(true).SetTitle(" Import key pair ")
	form.SetButtonStyle(buttonStyle).SetButtonActivatedStyle(buttonActivatedStyle)
	form.AddInputField("Name", "", 40, nil, nil)
	form.AddInputField("Public key or file", "~/.ssh/id_ed25519.pub", 40, nil, nil)
	form.AddButton("Import", func() {
		name := strings.TrimSpace(form.GetFormItemByLabel("Name").(*tview.InputField).GetText())
		if name == "" {
			a.ShowError(errors.New("enter a name"))
			return
		}
		key, err := readPublicKey(form.GetFormItemByLabel("Public key or file").(*tview.InputField).GetText())
		if err != nil {
			a.ShowError(err)
			return
		}
		text := fmt.Sprintf("Import key pair %v?\n%v", name, summarizePublicKey(key))
		a.confirm(tview.Escape(text), []confirmAction{{
			Label: "Import",
			Run:   func() error { return r.ImportKeyPair(a.ctx, name, key) },
		}}, func() {
			closeForm()
			done()
		})
	})
	form.AddButton("Cancel", closeForm)

	centered := tview.NewGrid().
		SetColumns(0, 70, 0).
		SetRows(0, 9, 0).
		AddItem(form, 1, 1, 1, 1, 0, 0, true)
	a.pages.AddPage("form", centered, true, true)
	a.app.SetFocus(form)
}

func (a *Application) deleteKeyPair(r *repo.EC2, v model.EC2KeyPair, done func()) {
	id := aws.ToString(v.KeyPairId)
	text := "Delete key pair " + describeKeyPair(v) + "?\n" +
		"Instances launched with it keep accepting the key; new ones can't use it."
	a.confirm(tview.Escape(text), []confirmAction{{
		Label: "Delete",
		Run:   func() error { return r.DeleteKeyPair(a.ctx, id) },
	}}, done)
}

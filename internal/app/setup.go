package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"

	"github.com/Theyashsawarkar/narada/internal/google"
	"github.com/Theyashsawarkar/narada/internal/store"
)

var validName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

// ErrDemo: the setup screen asked to try the demo instead.
var ErrDemo = errors.New("demo")

// HasClient reports whether an OAuth client is installed (always true
// against the fake Google).
func (a *App) HasClient() bool {
	if google.FakeURL() != "" {
		return true
	}
	_, err := google.LoadClient(a.Paths.ClientFile(), nil)
	return err == nil
}

// InstallClient checks an OAuth client JSON and saves it as client.json.
func (a *App) InstallClient(data []byte) error {
	return a.InstallAccountClient("", data)
}

// InstallAccountClient saves an OAuth client for one account only
// (client-<account>.json); "" is the shared client.json. It returns the
// path it wrote via Paths.AccountClientFile.
func (a *App) InstallAccountClient(account string, data []byte) error {
	if _, err := google.ParseClient(data, nil); err != nil {
		return err
	}
	path := a.Paths.ClientFile()
	if account != "" {
		if !validName.MatchString(account) {
			return errors.New("an account name is one word of letters, digits, - or _, like work or personal")
		}
		path = filepath.Join(a.Paths.Config, "client-"+account+".json")
	}
	return os.WriteFile(path, data, 0o600)
}

// SignIn signs an account in through the browser and adds it. say gets
// the sign-in URL in case the browser doesn't open.
func (a *App) SignIn(ctx context.Context, name, email string, chat bool, say func(url string)) error {
	if !validName.MatchString(name) {
		return errors.New("an account name is one word of letters, digits, - or _, like work or personal")
	}
	if google.FakeURL() == "" {
		conf, err := google.LoadClient(a.Paths.AccountClientFile(name), google.Scopes(chat))
		if err != nil {
			return err
		}
		tok, err := google.SignIn(ctx, conf, email, say)
		if err != nil {
			return err
		}
		if tok.RefreshToken == "" {
			return errors.New("google gave no refresh token; remove narada from https://myaccount.google.com/permissions and try again")
		}
		if err := a.Tokens.Save(name, tok); err != nil {
			return err
		}
	}
	a.SignedInOrOut(name)
	if err := a.Store.AddAccount(store.Account{Name: name, Email: email, Chat: chat}); err != nil {
		return err
	}
	// the address it signed in as (the one typed may be empty or another)
	if c, err := a.Client(name); err == nil {
		if got, _, err := c.Profile(ctx); err == nil && got != "" {
			_ = a.Store.AddAccount(store.Account{Name: name, Email: got, Chat: chat})
		}
	}
	return nil
}

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"runtime"

	"github.com/godbus/dbus/v5"
)

// The keychain keeps OIDC refresh tokens over a restart, as PuddleJumper
// does: the desktop's Secret Service (GNOME Keyring, KWallet), service
// "PuddleJumper", one item per server ("oidc host:port"), its secret
// {"issuer", "refresh_token"}. Without one (or locked) a sign-in is kept
// for the run only.

// keychain keeps refresh tokens; calls block (D-Bus), off the app's
// goroutine.
type keychain interface {
	read(key string) (issuer, refresh string, err error)
	write(key, issuer, refresh string) error
	remove(key string) error
}

const keychainService = "PuddleJumper"

// secretService is the desktop's keychain.
type secretService struct{}

type ssSecret struct {
	Session     dbus.ObjectPath
	Params      []byte
	Value       []byte
	ContentType string
}

const (
	ssName = "org.freedesktop.secrets"
	ssPath = dbus.ObjectPath("/org/freedesktop/secrets")
)

func (secretService) attrs(key string) map[string]string {
	return map[string]string{"service": keychainService, "account": key}
}

// open is a connection and a plain session (the bus is the user's own).
func (secretService) open() (*dbus.Conn, dbus.ObjectPath, error) {
	conn, err := dbus.SessionBus()
	if err != nil {
		return nil, "", err
	}
	var out dbus.Variant
	var session dbus.ObjectPath
	if err := conn.Object(ssName, ssPath).Call("org.freedesktop.Secret.Service.OpenSession", 0, "plain", dbus.MakeVariant("")).
		Store(&out, &session); err != nil {
		return nil, "", fmt.Errorf("the keychain: %w", err)
	}
	return conn, session, nil
}

func (k secretService) search(conn *dbus.Conn, key string) ([]dbus.ObjectPath, error) {
	var unlocked, locked []dbus.ObjectPath
	err := conn.Object(ssName, ssPath).Call("org.freedesktop.Secret.Service.SearchItems", 0, k.attrs(key)).Store(&unlocked, &locked)
	return unlocked, err
}

func (k secretService) read(key string) (string, string, error) {
	conn, session, err := k.open()
	if err != nil {
		return "", "", err
	}
	items, err := k.search(conn, key)
	if err != nil || len(items) == 0 {
		return "", "", err
	}
	var s ssSecret
	if err := conn.Object(ssName, items[0]).Call("org.freedesktop.Secret.Item.GetSecret", 0, session).Store(&s); err != nil {
		return "", "", err
	}
	var v struct {
		Issuer       string `json:"issuer"`
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.Unmarshal(s.Value, &v); err != nil {
		return "", "", err
	}
	return v.Issuer, v.RefreshToken, nil
}

func (k secretService) write(key, issuer, refresh string) error {
	conn, session, err := k.open()
	if err != nil {
		return err
	}
	value, _ := json.Marshal(map[string]string{"issuer": issuer, "refresh_token": refresh})
	props := map[string]dbus.Variant{
		"org.freedesktop.Secret.Item.Label":      dbus.MakeVariant("PuddleJumper: " + key),
		"org.freedesktop.Secret.Item.Attributes": dbus.MakeVariant(k.attrs(key)),
	}
	var item, prompt dbus.ObjectPath
	err = conn.Object(ssName, "/org/freedesktop/secrets/aliases/default").Call("org.freedesktop.Secret.Collection.CreateItem", 0,
		props, ssSecret{Session: session, Value: value, ContentType: "application/json"}, true).Store(&item, &prompt)
	if err != nil {
		return err
	}
	if prompt != "/" {
		// Locked: unlocking asks, and a sign-in shouldn't wait on that.
		conn.Object(ssName, prompt).Call("org.freedesktop.Secret.Prompt.Dismiss", 0)
		return errors.New("the keychain is locked")
	}
	return nil
}

func (k secretService) remove(key string) error {
	conn, _, err := k.open()
	if err != nil {
		return err
	}
	items, err := k.search(conn, key)
	if err != nil {
		return err
	}
	for _, it := range items {
		var prompt dbus.ObjectPath
		conn.Object(ssName, it).Call("org.freedesktop.Secret.Item.Delete", 0).Store(&prompt)
	}
	return nil
}

// openBrowser shows a page in the desktop's browser.
func openBrowser(url string) error {
	opener := "xdg-open"
	if runtime.GOOS == "darwin" {
		opener = "open"
	}
	cmd := exec.Command(opener, url)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

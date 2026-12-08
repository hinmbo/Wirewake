// Command release holds the maintainer's two signing steps for releases:
//
//	go run ./scripts/release keygen [-key FILE]   make the signing key, once
//	go run ./scripts/release sign -key FILE FILE  write FILE.sig for a checksum list
//	go run ./scripts/release pubkey [-key FILE]   put the key's public half in the code
//	go run ./scripts/release verify [-key FILE]   check the code holds that public half
//
// The private key never leaves the maintainer's computer; only its public half
// goes into the program (internal/update/pubkey.txt), which is what lets
// `wirewake update` trust a release.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const pubkeyFile = "internal/update/pubkey.txt"

func defaultKey() string {
	if k := os.Getenv("WIREWAKE_RELEASE_KEY"); k != "" {
		return k
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "wirewake-release", "release.key")
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: release keygen [-key FILE] | release sign -key FILE FILE")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "keygen":
		err = keygen(os.Args[2:])
	case "sign":
		err = sign(os.Args[2:])
	case "pubkey":
		err = pubkey(os.Args[2:], false)
	case "verify":
		err = pubkey(os.Args[2:], true)
	default:
		err = errors.New("unknown command " + os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
}

func keygen(args []string) error {
	fs := flag.NewFlagSet("keygen", flag.ExitOnError)
	keyPath := fs.String("key", defaultKey(), "where to keep the private key")
	fs.Parse(args)
	if _, err := os.Stat(*keyPath); err == nil {
		return fmt.Errorf("%s already exists; a second key would lock out every installed copy. Remove it only if you mean to", *keyPath)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(*keyPath), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(*keyPath, []byte(base64.StdEncoding.EncodeToString(priv)+"\n"), 0o600); err != nil {
		return err
	}
	if err := writePub(pub); err != nil {
		return err
	}
	fmt.Printf("Private key written to %s (readable only by you).\nPublic key written to %s.\n\n", *keyPath, pubkeyFile)
	fmt.Println("Back the private key up somewhere safe and private. Anyone holding it can publish")
	fmt.Println("updates that installed copies will accept; if you lose it, installed copies can no")
	fmt.Println("longer take updates and people must reinstall by hand.")
	fmt.Println("Commit the public key BEFORE you publish the first release: copies built without it")
	fmt.Println("cannot verify updates.")
	return nil
}

func sign(args []string) error {
	fs := flag.NewFlagSet("sign", flag.ExitOnError)
	keyPath := fs.String("key", defaultKey(), "the private key")
	fs.Parse(args)
	if fs.NArg() != 1 {
		return errors.New("name the file to sign")
	}
	priv, err := loadPrivate(*keyPath)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		return err
	}
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, data))
	return os.WriteFile(fs.Arg(0)+".sig", []byte(sig+"\n"), 0o644)
}

func writePub(pub ed25519.PublicKey) error {
	old, err := os.ReadFile(pubkeyFile)
	if err != nil {
		return fmt.Errorf("run this from the project folder: %w", err)
	}
	var keep []string
	for _, l := range strings.Split(string(old), "\n") {
		if strings.HasPrefix(l, "#") {
			keep = append(keep, l)
		}
	}
	return os.WriteFile(pubkeyFile, []byte(strings.Join(keep, "\n")+"\n"+hex.EncodeToString(pub)+"\n"), 0o644)
}

func loadPrivate(path string) (ed25519.PrivateKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(b) != ed25519.PrivateKeySize {
		return nil, errors.New("that is not a Wirewake signing key")
	}
	return ed25519.PrivateKey(b), nil
}

// pubkey writes the private key's public half into the code, or with check set
// only says whether the code already holds it.
func pubkey(args []string, check bool) error {
	fs := flag.NewFlagSet("pubkey", flag.ExitOnError)
	keyPath := fs.String("key", defaultKey(), "the private key")
	fs.Parse(args)
	priv, err := loadPrivate(*keyPath)
	if err != nil {
		return err
	}
	pub := priv.Public().(ed25519.PublicKey)
	if !check {
		if err := writePub(pub); err != nil {
			return err
		}
		fmt.Println("Public key written to", pubkeyFile)
		return nil
	}
	data, err := os.ReadFile(pubkeyFile)
	if err != nil {
		return err
	}
	for _, l := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(l) == hex.EncodeToString(pub) {
			return nil
		}
	}
	return fmt.Errorf("%s does not hold the public half of %s; run: go run ./scripts/release pubkey", pubkeyFile, *keyPath)
}

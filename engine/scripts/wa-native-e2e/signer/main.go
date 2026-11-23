// Synthetic Ed25519 signer for the e2e check. "keygen <dir>" writes a key pair;
// "sign <dir>" reads payload JSON on stdin and prints a v1 owner_authorization token.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func main() {
	dir := os.Args[2]
	switch os.Args[1] {
	case "keygen":
		pub, key, _ := ed25519.GenerateKey(rand.Reader)
		os.WriteFile(filepath.Join(dir, "key"), key, 0600)
		fmt.Print(base64.StdEncoding.EncodeToString(pub))
	case "sign":
		key, _ := os.ReadFile(filepath.Join(dir, "key"))
		raw, _ := io.ReadAll(os.Stdin)
		b := base64.RawURLEncoding
		fmt.Print("v1." + b.EncodeToString(raw) + "." + b.EncodeToString(ed25519.Sign(ed25519.PrivateKey(key), raw)))
	}
}

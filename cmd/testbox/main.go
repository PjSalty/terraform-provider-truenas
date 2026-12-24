// Command testbox turns a machine that booted the TrueNAS installer into a
// ready acceptance-test box, without a console: it installs TrueNAS, creates
// the test pool and writes an API key to a file. With -wait it only waits for
// an installed box to finish booting. Its `releases` and `resolve` commands
// read TrueNAS's release metadata for the acceptance matrix.
// scripts/testbox-vm.sh is its caller.
package main

import (
	"context"
	"crypto/rand"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"
)

// The box is always the VM on this machine. Its address is not an option,
// because Install wipes a disk and nothing here can check a certificate.
const (
	// The installer has no TLS listener, so its RPC is plaintext.
	// nosemgrep: javascript.lang.security.detect-insecure-websocket.detect-insecure-websocket -- loopback only, and the installer offers nothing else
	installerEndpoint = "ws://127.0.0.1:8080/ws"
	// Always TLS: TrueNAS revokes an API key presented over plain HTTP.
	apiEndpoint = "wss://127.0.0.1:8443/api/current"

	bootDiskBytes = 32 << 30
	poolName      = "test"
	// keyName must not start with tf-acc-: the sweepers delete what does.
	keyName = "acceptance"
)

func main() {
	log.SetFlags(log.Ltime)
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	if len(os.Args) > 1 && (os.Args[1] == "releases" || os.Args[1] == "resolve") {
		return printQuery(os.Args[1:])
	}
	keyFile := flag.String("key-file", "", "file the API key is written to, or read from with -wait")
	wait := flag.Bool("wait", false, "only wait until the installed box is ready")
	timeout := flag.Duration("timeout", 40*time.Minute, "give up after this long")
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	if *wait {
		return awaitBox(ctx, *keyFile)
	}
	return build(ctx, *keyFile)
}

// build installs TrueNAS on the box and leaves a working API key in keyFile.
func build(ctx context.Context, keyFile string) error {
	if err := retry(ctx, "the installer", func() error {
		_, err := ProbeInstaller(ctx, installerEndpoint)
		return err
	}); err != nil {
		return err
	}
	// Nobody logs in with the password: the key is minted right after boot.
	password := rand.Text()
	if err := Install(ctx, InstallOptions{
		Endpoint: installerEndpoint, BootDiskBytes: bootDiskBytes, Password: password, Logf: log.Printf,
	}); err != nil {
		return err
	}
	key, err := Provision(ctx, ProvisionOptions{
		Endpoint: apiEndpoint, Password: password, Pool: poolName, KeyName: keyName,
		BootTimeout: 20 * time.Minute, Logf: log.Printf,
	})
	if err != nil {
		return err
	}
	return os.WriteFile(keyFile, []byte(key+"\n"), 0o600)
}

// awaitBox returns once the key in keyFile logs in and the box reports ready.
func awaitBox(ctx context.Context, keyFile string) error {
	key, err := os.ReadFile(keyFile) //nolint:gosec // the caller names the file on the command line
	if err != nil {
		return err
	}
	return retry(ctx, "the box", func() error {
		return verifyKey(ctx, apiEndpoint, strings.TrimSpace(string(key)))
	})
}

// retry calls try until it succeeds or ctx ends, and then reports the last error.
func retry(ctx context.Context, what string, try func() error) error {
	log.Printf("waiting for %s", what)
	for {
		err := try()
		if err == nil {
			return nil
		}
		if sleep(ctx, pollInterval) != nil {
			return fmt.Errorf("waiting for %s: %w", what, err)
		}
	}
}

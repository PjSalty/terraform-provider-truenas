package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	// AdminUser is the account the installer creates and the owner of the API
	// key minted afterwards.
	AdminUser = "truenas_admin"

	// bootPool is the pool name every TrueNAS installation uses for its OS.
	bootPool = "boot-pool"

	// restartMethod leaves the installer once it has finished. It is only ever
	// sent to the installer, on a box whose installation has completed.
	restartMethod = "reboot"

	// callTimeout bounds one ordinary request. The long ones (the installation
	// itself, a pool creation) are bounded by the caller's context instead.
	callTimeout = 30 * time.Second

	// restartGrace is how long to wait for a reply to restartMethod that
	// normally never comes.
	restartGrace = 15 * time.Second
)

// pollInterval paces every wait-for-the-box loop in this package. A variable
// only so the tests do not have to sit through it.
var pollInterval = 10 * time.Second

// Disk is one disk as the installer reports it.
type Disk struct {
	Name       string      `json:"name"`
	Size       int64       `json:"size"`
	Model      string      `json:"model"`
	ZFSMembers []ZFSMember `json:"zfs_members"`
}

// ZFSMember is a partition of a Disk that already belongs to a pool.
type ZFSMember struct {
	Name string `json:"name"`
	Pool string `json:"pool"`
}

// String renders a disk the way an operator would describe it.
func (d Disk) String() string {
	return fmt.Sprintf("%s (%s, %s)", d.Name, gib(d.Size), d.Model)
}

// InstallerState is what the installer reports before anything is changed.
type InstallerState struct {
	Version string
	// Adopted means another client holds the installer's access key. Version
	// and Disks are empty then: an adopted installer answers nothing else to a
	// client that cannot present the key.
	Adopted bool
	Disks   []Disk
}

// installerInfo is the installer's system_info result.
type installerInfo struct {
	Version   string  `json:"version"`
	Running   bool    `json:"installation_running"`
	Completed bool    `json:"installation_completed"`
	Error     *string `json:"installation_error"`
}

// InstallOptions configures Install.
type InstallOptions struct {
	// Endpoint is the installer RPC URL, installerEndpoint outside the tests.
	Endpoint string
	// BootDisk names the disk to install onto. Empty selects the one disk of
	// exactly BootDiskBytes.
	BootDisk      string
	BootDiskBytes int64
	// Password becomes the AdminUser password of the installed system.
	Password string
	// Logf receives progress lines. It must not be nil.
	Logf func(format string, args ...any)
}

// quick is call with the ordinary per-request timeout.
func (c *rpcConn) quick(ctx context.Context, method string, out any, params ...any) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	return c.call(ctx, method, out, params...)
}

// ProbeInstaller reads the installer's state without changing it. It is how a
// caller tells a box that is waiting in the installer from one that is already
// installed: an installed system does not answer here.
func ProbeInstaller(ctx context.Context, endpoint string) (*InstallerState, error) {
	c, err := dial(ctx, endpoint, nil)
	if err != nil {
		return nil, err
	}
	defer c.close()

	st := &InstallerState{}
	if err := c.quick(ctx, "is_adopted", &st.Adopted); err != nil {
		return nil, err
	}
	if st.Adopted {
		return st, nil
	}
	var info installerInfo
	if err := c.quick(ctx, "system_info", &info); err != nil {
		return nil, err
	}
	st.Version = info.Version
	if err := c.quick(ctx, "list_disks", &st.Disks); err != nil {
		return nil, err
	}
	return st, nil
}

// PickBootDisk chooses the installation target: the named disk when name is
// set, otherwise the one disk of exactly sizeBytes.
//
// Size, not position, because position lies: a boot disk attached first can
// still come up as sdc in the guest. Installing to the first disk would then
// put the OS on a pool disk, and the firmware would find nothing to boot.
//
// It refuses a disk that belongs to a data pool, and refuses to proceed while
// another disk still carries a boot pool: two boot pools make the installed
// system fail to import its own, and erasing the stray one is a decision for a
// person, not a default.
func PickBootDisk(disks []Disk, name string, sizeBytes int64) (Disk, error) {
	var matches []Disk
	for _, d := range disks {
		if (name != "" && d.Name == name) || (name == "" && d.Size == sizeBytes) {
			matches = append(matches, d)
		}
	}
	switch {
	case name != "" && len(matches) == 0:
		return Disk{}, fmt.Errorf("no disk named %q; the installer reports: %s", name, describe(disks))
	case len(matches) != 1:
		return Disk{}, fmt.Errorf("want exactly one %s disk to install onto, found %d; the installer reports: %s (name the target explicitly to override)",
			gib(sizeBytes), len(matches), describe(disks))
	}
	boot := matches[0]

	for _, m := range boot.ZFSMembers {
		if m.Pool != bootPool {
			return Disk{}, fmt.Errorf("disk %s is a member of pool %q; refusing to install over a data pool", boot.Name, m.Pool)
		}
	}
	for _, d := range disks {
		if d.Name == boot.Name {
			continue
		}
		for _, m := range d.ZFSMembers {
			if m.Pool == bootPool {
				return Disk{}, fmt.Errorf("disk %s also carries a %s; two of them stop the installed system importing its own, so erase or detach it first", d.Name, bootPool)
			}
		}
	}
	return boot, nil
}

// Install drives the installer: install onto the boot disk with the given
// admin password, then restart the box out of the installer. It returns once
// the restart has been requested; Provision is what waits for the installed
// system to come up.
//
// The installer is deliberately not adopted. Adoption makes it issue an access
// key exactly once and refuse everyone who cannot present it, so a run that
// died after adopting would lock every later run out until the VM was
// restarted by hand. Unadopted, a second run simply finds the installation
// running or finished and carries on from there.
func Install(ctx context.Context, opts InstallOptions) error {
	c, err := dial(ctx, opts.Endpoint, nil)
	if err != nil {
		return err
	}
	// c is replaced if the connection has to be re-established, so close
	// whichever one is current on the way out.
	defer func() { c.close() }()

	var adopted bool
	if err := c.quick(ctx, "is_adopted", &adopted); err != nil {
		return err
	}
	if adopted {
		return errors.New("the installer has been adopted by another client and answers only to its access key; restart the VM into the installer to release it")
	}
	var info installerInfo
	if err := c.quick(ctx, "system_info", &info); err != nil {
		return err
	}

	switch {
	case info.Completed:
		opts.Logf("the installer reports a finished installation")
	case info.Running:
		opts.Logf("an installation is already running on this box, waiting for it")
		resumed, err := awaitInstallation(ctx, opts.Endpoint)
		if err != nil {
			return err
		}
		c.close()
		c = resumed
	default:
		if c, err = runInstall(ctx, c, info.Version, opts); err != nil {
			return err
		}
	}
	opts.Logf("installation finished, restarting the box out of the installer")

	// Silence is the expected answer here: the box goes down before it can
	// reply. Only an explicit refusal is a failure, and whether the restart
	// actually happened is established by Provision reaching the new system.
	rctx, cancel := context.WithTimeout(ctx, restartGrace)
	defer cancel()
	var rpcErr *rpcError
	if err := c.call(rctx, restartMethod, nil); errors.As(err, &rpcErr) {
		return fmt.Errorf("the installer refused to restart: %w", err)
	}
	return nil
}

// runInstall picks the boot disk and runs the installation on c. It returns
// the connection to use afterwards, which is a new one if c broke on the way.
// On error the returned connection is still safe to close.
func runInstall(ctx context.Context, c *rpcConn, version string, opts InstallOptions) (*rpcConn, error) {
	var disks []Disk
	if err := c.quick(ctx, "list_disks", &disks); err != nil {
		return c, err
	}
	boot, err := PickBootDisk(disks, opts.BootDisk, opts.BootDiskBytes)
	if err != nil {
		return c, err
	}

	opts.Logf("installing TrueNAS %s onto %s", version, boot)
	c.notify = progressLogger(opts.Logf)
	err = c.call(ctx, "install", nil, map[string]any{
		"disks": []string{boot.Name},
		// Protective-MBR boot flag off: SeaBIOS and UEFI both boot without
		// it, and some UEFI firmware refuses a disk that has it set.
		"set_pmbr":       false,
		"authentication": map[string]any{"username": AdminUser, "password": opts.Password},
	})
	c.notify = nil

	var rpcErr *rpcError
	switch {
	case err == nil:
		return c, nil
	case errors.As(err, &rpcErr):
		return c, fmt.Errorf("installation failed: %w", err)
	}
	// The stream broke while the installer was working. The installation runs
	// inside the installer and does not need this connection, so ask how it
	// went instead of guessing.
	opts.Logf("lost the installer connection mid-install (%v); asking it how the installation went", err)
	resumed, err := awaitInstallation(ctx, opts.Endpoint)
	if err != nil {
		return c, err
	}
	c.close()
	return resumed, nil
}

// awaitInstallation polls the installer until the installation it is running
// has finished, and returns a connection ready for the restart call.
func awaitInstallation(ctx context.Context, endpoint string) (*rpcConn, error) {
	for {
		c, err := dial(ctx, endpoint, nil)
		if err == nil {
			var info installerInfo
			if err = c.quick(ctx, "system_info", &info); err == nil {
				switch {
				case info.Completed:
					return c, nil
				case !info.Running:
					c.close()
					if info.Error != nil {
						return nil, fmt.Errorf("installation failed: %s", *info.Error)
					}
					return nil, errors.New("the installer is idle with neither a result nor an error: the installation did not finish")
				}
			}
			c.close()
		}
		// An answer that is a refusal will not improve with waiting. Anything
		// else is the box being briefly unreachable.
		var rpcErr *rpcError
		if errors.As(err, &rpcErr) {
			return nil, fmt.Errorf("asking the installer how the installation went: %w", err)
		}
		if serr := sleep(ctx, pollInterval); serr != nil {
			return nil, fmt.Errorf("waiting for the installation to finish: %w", serr)
		}
	}
}

// progressLogger turns the installer's progress calls into log lines. The
// installer reports far more often than is worth reading, so a line is only
// written when the step changes or the percentage has moved five points.
func progressLogger(logf func(string, ...any)) func(string, json.RawMessage) {
	lastMsg, lastPct := "", -100.0
	return func(method string, raw json.RawMessage) {
		if method != "installation_progress" {
			return
		}
		var p []struct {
			Progress float64 `json:"progress"`
			Message  string  `json:"message"`
		}
		if err := json.Unmarshal(raw, &p); err != nil || len(p) == 0 {
			return
		}
		pct := p[0].Progress * 100
		if p[0].Message == lastMsg && pct < lastPct+5 {
			return
		}
		lastMsg, lastPct = p[0].Message, pct
		logf("  [%3.0f%%] %s", pct, p[0].Message)
	}
}

// gib formats a byte count in whole GiB, which is how these disks are sized.
func gib(n int64) string {
	return fmt.Sprintf("%d GiB", n>>30)
}

// describe lists disks for an error message.
func describe(disks []Disk) string {
	if len(disks) == 0 {
		return "no disks"
	}
	parts := make([]string, len(disks))
	for i, d := range disks {
		parts[i] = d.String()
	}
	return strings.Join(parts, ", ")
}

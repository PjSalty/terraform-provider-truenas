package main

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"
)

// jobPollInterval paces the wait for a middleware job. A variable only so the
// tests do not have to sit through it.
var jobPollInterval = 2 * time.Second

// maxRejections is how many consecutive refused logins end the wait for the
// installed system. One refusal can be middleware still loading its accounts;
// three in a row, ten seconds apart, is a wrong password.
const maxRejections = 3

// errRejected marks a login the box answered and refused.
var errRejected = errors.New("the box refused the login")

// ProvisionOptions configures Provision.
type ProvisionOptions struct {
	// Endpoint is the middleware RPC URL, apiEndpoint outside the tests.
	Endpoint string
	// Password is the AdminUser password set at installation.
	Password string
	// Pool is created as a mirror of every unused disk if no pool of that
	// name exists. An existing one is left exactly as it is.
	Pool string
	// KeyName names the API key. An existing key of that name is reset, so a
	// second run rotates the key rather than piling up new ones.
	KeyName string
	// BootTimeout bounds the wait for the installed system to answer.
	BootTimeout time.Duration
	// Logf receives progress lines. It must not be nil.
	Logf func(format string, args ...any)
}

// Provision waits for the installed system, creates the pool if it is missing
// and returns a fresh API key for AdminUser. The key has no expiry: an expired
// key on a box nobody logs into is how unattended tests go dark.
func Provision(ctx context.Context, opts ProvisionOptions) (string, error) {
	c, err := awaitMiddleware(ctx, opts)
	if err != nil {
		return "", err
	}
	defer c.close()

	if err := ensurePool(ctx, c, opts); err != nil {
		return "", err
	}
	key, err := mintKey(ctx, c, opts)
	if err != nil {
		return "", err
	}
	if err := verifyKey(ctx, opts.Endpoint, key); err != nil {
		return "", err
	}
	return key, nil
}

// awaitMiddleware polls until the box accepts the admin login and reports
// itself ready, and returns that authenticated connection.
func awaitMiddleware(ctx context.Context, opts ProvisionOptions) (*rpcConn, error) {
	deadline := time.Now().Add(opts.BootTimeout)
	rejections := 0
	announced := false
	for {
		c, err := loginReady(ctx, opts.Endpoint, map[string]any{
			"mechanism": "PASSWORD_PLAIN",
			"username":  AdminUser,
			"password":  opts.Password,
		})
		if err == nil {
			return c, nil
		}
		if errors.Is(err, errRejected) {
			rejections++
			if rejections >= maxRejections {
				return nil, fmt.Errorf("%w %d times running as %s: the password on record is not the one this box was installed with", err, rejections, AdminUser)
			}
		} else {
			rejections = 0
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("the installed system did not come up within %s: %w", opts.BootTimeout, err)
		}
		if !announced {
			opts.Logf("waiting for the installed system to answer on %s", opts.Endpoint)
			announced = true
		}
		if serr := sleep(ctx, pollInterval); serr != nil {
			return nil, fmt.Errorf("waiting for the installed system: %w", serr)
		}
	}
}

// loginReady opens a connection, authenticates with the given auth.login_ex
// argument and confirms the system has finished booting. On success the
// caller owns the connection.
func loginReady(ctx context.Context, endpoint string, credentials map[string]any) (*rpcConn, error) {
	c, err := dial(ctx, endpoint, selfSignedClient())
	if err != nil {
		return nil, err
	}
	var auth struct {
		ResponseType string `json:"response_type"`
	}
	if err := c.quick(ctx, "auth.login_ex", &auth, credentials); err != nil {
		c.close()
		return nil, err
	}
	switch auth.ResponseType {
	case "SUCCESS":
	case "AUTH_ERR":
		c.close()
		return nil, errRejected
	default:
		// OTP_REQUIRED and the like. Deliberately not echoing the body: an
		// auth response is where a credential is most likely to be reflected.
		c.close()
		return nil, fmt.Errorf("auth.login_ex answered %q, which an unattended client cannot satisfy", auth.ResponseType)
	}
	var ready bool
	if err := c.quick(ctx, "system.ready", &ready); err != nil {
		c.close()
		return nil, err
	}
	if !ready {
		c.close()
		return nil, errors.New("middleware is up but the system is still booting")
	}
	return c, nil
}

// ensurePool creates opts.Pool as a mirror of the box's unused disks unless a
// pool of that name already exists.
func ensurePool(ctx context.Context, c *rpcConn, opts ProvisionOptions) error {
	var pools []struct {
		Name string `json:"name"`
	}
	if err := c.quick(ctx, "pool.query", &pools, []any{[]any{"name", "=", opts.Pool}}); err != nil {
		return err
	}
	// Compare here as well as in the filter. A query filter the server does
	// not understand can come back as the whole unfiltered collection, and
	// "some pool exists" must not be read as "this pool exists".
	for _, p := range pools {
		if p.Name == opts.Pool {
			opts.Logf("pool %q already exists, leaving it as it is", opts.Pool)
			return nil
		}
	}

	var unused []struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
	}
	if err := c.quick(ctx, "disk.get_unused", &unused); err != nil {
		return err
	}
	if len(unused) < 2 {
		return fmt.Errorf("pool %q needs at least two unused disks to mirror, the box reports %d", opts.Pool, len(unused))
	}
	names := make([]string, len(unused))
	for i, d := range unused {
		names[i] = d.Name
	}
	sort.Strings(names)

	opts.Logf("creating pool %q as a mirror of %v", opts.Pool, names)
	var job int64
	err := c.quick(ctx, "pool.create", &job, map[string]any{
		"name":     opts.Pool,
		"topology": map[string]any{"data": []any{map[string]any{"type": "MIRROR", "disks": names}}},
		// Virtual disks often report no serial at all, which TrueNAS counts
		// as every disk sharing one.
		"allow_duplicate_serials": true,
	})
	if err != nil {
		return err
	}
	return awaitJob(ctx, c, "pool.create", job)
}

// awaitJob polls a middleware job to a terminal state. ctx bounds the wait.
func awaitJob(ctx context.Context, c *rpcConn, method string, id int64) error {
	for {
		var jobs []struct {
			State string `json:"state"`
			Error string `json:"error"`
		}
		if err := c.quick(ctx, "core.get_jobs", &jobs, []any{[]any{"id", "=", id}}); err != nil {
			return err
		}
		if len(jobs) != 1 {
			return fmt.Errorf("%s: job %d: want one job back, got %d", method, id, len(jobs))
		}
		switch jobs[0].State {
		case "SUCCESS":
			return nil
		case "FAILED":
			return fmt.Errorf("%s: job %d failed: %s", method, id, jobs[0].Error)
		case "ABORTED":
			return fmt.Errorf("%s: job %d was aborted", method, id)
		case "RUNNING", "WAITING":
		default:
			return fmt.Errorf("%s: job %d: unknown state %q", method, id, jobs[0].State)
		}
		if err := sleep(ctx, jobPollInterval); err != nil {
			return fmt.Errorf("%s: waiting for job %d: %w", method, id, err)
		}
	}
}

// mintKey returns a new API key value for AdminUser, resetting the key named
// opts.KeyName if it exists and creating it otherwise.
func mintKey(ctx context.Context, c *rpcConn, opts ProvisionOptions) (string, error) {
	var keys []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	if err := c.quick(ctx, "api_key.query", &keys, []any{[]any{"name", "=", opts.KeyName}}); err != nil {
		return "", err
	}

	var minted struct {
		Key string `json:"key"`
	}
	existing := int64(-1)
	for _, k := range keys {
		if k.Name == opts.KeyName {
			existing = k.ID
		}
	}
	if existing >= 0 {
		opts.Logf("API key %q exists, resetting it", opts.KeyName)
		if err := c.quick(ctx, "api_key.update", &minted, existing, map[string]any{"reset": true}); err != nil {
			return "", err
		}
	} else {
		opts.Logf("creating API key %q for %s", opts.KeyName, AdminUser)
		if err := c.quick(ctx, "api_key.create", &minted, map[string]any{"name": opts.KeyName, "username": AdminUser}); err != nil {
			return "", err
		}
	}
	if minted.Key == "" {
		return "", errors.New("the box answered without a key value; the key exists there but is unknown here, run again to reset it")
	}
	return minted.Key, nil
}

// verifyKey proves the key works the way its consumers will use it: a new
// connection that authenticates with nothing else.
func verifyKey(ctx context.Context, endpoint, key string) error {
	c, err := loginReady(ctx, endpoint, map[string]any{
		"mechanism": "API_KEY_PLAIN",
		"username":  AdminUser,
		"api_key":   key,
	})
	if err != nil {
		return fmt.Errorf("the new API key does not authenticate: %w", err)
	}
	c.close()
	return nil
}

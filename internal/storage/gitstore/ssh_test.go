package gitstore

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"

	gitssh "github.com/go-git/go-git/v5/plumbing/transport/ssh"
	"golang.org/x/crypto/ssh"

	"github.com/erga-sh/erga/internal/storage"
)

// TestSSHTransport covers ADR-0003 prototype item 5b without a hosted
// remote: go-git's SSH client pushes, clones, and fetches through an SSH
// server on 127.0.0.1 that runs the real git-upload-pack and
// git-receive-pack against a local bare repository. The client side,
// including the SSH handshake, public key authentication, and host key
// verification, is exactly what erga uses for a hosted remote.
func TestSSHTransport(t *testing.T) {
	git := gitPath(t)

	remote := filepath.Join(t.TempDir(), "remote.git")
	runGit(t, nil, "init", "-q", "--bare", "--initial-branch=main", remote)

	srv := startSSHServer(t, git)
	url := "ssh://erga@" + srv.addr + "/" + strings.TrimPrefix(filepath.ToSlash(remote), "/")

	a, wa := newRepo(t)
	writeFile(t, wa, "task.md", "over ssh")
	if err := wa.StageAll(ctx); err != nil {
		t.Fatal(err)
	}
	first, err := wa.Commit(ctx, storage.CommitRequest{Message: "first", Author: testAuthor, Metadata: fullMetadata()})
	if err != nil {
		t.Fatal(err)
	}

	if err := a.Push(ctx, url, mainSpec); err != nil {
		t.Fatalf("Push over SSH: %v", err)
	}
	if got := runGit(t, nil, "--git-dir", remote, "rev-parse", "main"); got != string(first.ID)+"\n" {
		t.Errorf("remote main = %q, want %s", got, first.ID)
	}

	b, err := Clone(ctx, url, filepath.Join(t.TempDir(), ".erga"))
	if err != nil {
		t.Fatalf("Clone over SSH: %v", err)
	}
	c, err := b.Commit(ctx, first.ID)
	if err != nil || !reflect.DeepEqual(c.Metadata, fullMetadata()) {
		t.Errorf("cloned commit metadata = %+v, %v", c.Metadata, err)
	}

	writeFile(t, wa, "plan.md", "- [ ] next\n")
	second := commitAll(t, wa, "second")
	if err := a.Push(ctx, url, mainSpec); err != nil {
		t.Fatalf("second Push over SSH: %v", err)
	}
	if err := b.Fetch(ctx, url, "refs/heads/main:refs/remotes/origin/main"); err != nil {
		t.Fatalf("Fetch over SSH: %v", err)
	}
	if got, err := b.Resolve(ctx, "refs/remotes/origin/main"); err != nil || got != second.ID {
		t.Errorf("fetched ref = %s, %v; want %s", got, err, second.ID)
	}

	// a client key the server does not know is refused
	stranger := newSigner(t)
	useClientKey(t, stranger, srv.hostKey)
	if err := a.Push(ctx, url, mainSpec); err == nil {
		t.Error("Push with an unknown client key succeeded")
	}
	// a server whose host key does not match is refused
	useClientKey(t, srv.clientKey, newSigner(t).PublicKey())
	if err := b.Fetch(ctx, url, "refs/heads/main:refs/remotes/origin/main"); err == nil {
		t.Error("Fetch from a server with an unexpected host key succeeded")
	}

	if n := srv.execs(); n < 4 {
		t.Errorf("server ran %d git commands, want at least 4", n)
	}
	fsck(t, a)
	fsck(t, b)
	runGit(t, nil, "--git-dir", remote, "fsck", "--strict", "--no-dangling")
}

type sshServer struct {
	addr      string
	hostKey   ssh.PublicKey
	clientKey ssh.Signer

	mu    sync.Mutex
	count int
}

func (s *sshServer) execs() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.count
}

func newSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// useClientKey makes go-git authenticate with key and accept only the
// given host key, for the rest of the test.
func useClientKey(t *testing.T, key ssh.Signer, host ssh.PublicKey) {
	t.Helper()
	previous := gitssh.DefaultAuthBuilder
	gitssh.DefaultAuthBuilder = func(user string) (gitssh.AuthMethod, error) {
		return &gitssh.PublicKeys{
			User:   user,
			Signer: key,
			HostKeyCallbackHelper: gitssh.HostKeyCallbackHelper{
				HostKeyCallback: ssh.FixedHostKey(host),
			},
		}, nil
	}
	t.Cleanup(func() { gitssh.DefaultAuthBuilder = previous })
}

// startSSHServer starts an SSH server on 127.0.0.1 that accepts one client
// key and runs git-upload-pack and git-receive-pack.
func startSSHServer(t *testing.T, git string) *sshServer {
	t.Helper()
	host, client := newSigner(t), newSigner(t)
	srv := &sshServer{hostKey: host.PublicKey(), clientKey: client}

	cfg := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if bytes.Equal(key.Marshal(), client.PublicKey().Marshal()) {
				return nil, nil
			}
			return nil, errors.New("unknown key")
		},
	}
	cfg.AddHostKey(host)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv.addr = ln.Addr().String()
	var wg sync.WaitGroup
	t.Cleanup(func() {
		_ = ln.Close()
		wg.Wait()
	})

	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				srv.serve(t, conn, cfg, git)
			}()
		}
	}()
	useClientKey(t, client, host.PublicKey())
	return srv
}

func (s *sshServer) serve(t *testing.T, conn net.Conn, cfg *ssh.ServerConfig, git string) {
	defer func() { _ = conn.Close() }()
	_, chans, reqs, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		return // refused handshakes are part of the test
	}
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		if nc.ChannelType() != "session" {
			_ = nc.Reject(ssh.UnknownChannelType, "sessions only")
			continue
		}
		ch, chReqs, err := nc.Accept()
		if err != nil {
			t.Errorf("accept channel: %v", err)
			return
		}
		go s.session(t, ch, chReqs, git)
	}
}

var drivePath = regexp.MustCompile(`^/[A-Za-z]:/`)

func (s *sshServer) session(t *testing.T, ch ssh.Channel, reqs <-chan *ssh.Request, git string) {
	defer func() { _ = ch.Close() }()
	for req := range reqs {
		if req.Type != "exec" {
			_ = req.Reply(false, nil) // env, pty, and others are not needed
			continue
		}
		var payload struct{ Command string }
		if err := ssh.Unmarshal(req.Payload, &payload); err != nil {
			_ = req.Reply(false, nil)
			return
		}
		service, quoted, _ := strings.Cut(payload.Command, " ")
		path := strings.ReplaceAll(strings.Trim(quoted, "'"), `'\''`, "'")
		if drivePath.MatchString(path) {
			path = path[1:] // ssh://host/C:/... on Windows
		}
		sub, ok := map[string]string{"git-upload-pack": "upload-pack", "git-receive-pack": "receive-pack"}[service]
		if !ok {
			_ = req.Reply(false, nil)
			return
		}
		_ = req.Reply(true, nil)
		s.mu.Lock()
		s.count++
		s.mu.Unlock()

		cmd := exec.Command(git, sub, path)
		cmd.Stdout = ch
		cmd.Stderr = ch.Stderr()
		stdin, err := cmd.StdinPipe()
		if err != nil {
			t.Errorf("stdin: %v", err)
			return
		}
		if err := cmd.Start(); err != nil {
			t.Errorf("start git %s: %v", sub, err)
			return
		}
		go func() {
			_, _ = io.Copy(stdin, ch)
			_ = stdin.Close()
		}()
		status := uint32(0)
		if err := cmd.Wait(); err != nil {
			status = 1
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				status = uint32(exit.ExitCode())
			}
		}
		_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{status}))
		return
	}
}

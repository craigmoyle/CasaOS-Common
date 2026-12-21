//go:build linux

package internalapi

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

func validName(name string) bool {
	return name != "" && name != "." && name != ".." && filepath.Base(name) == name && !strings.ContainsRune(name, 0)
}

// openPrivate resolves links from pinned, trusted directories and checks every ancestor.
func openPrivate(runtimePath string, create bool) (int, error) {
	if runtimePath == "" {
		return -1, errors.New("empty runtime path")
	}
	path := runtimePath
	if !filepath.IsAbs(path) {
		cwd, err := os.Getwd()
		if err != nil {
			return -1, err
		}
		path = cwd + "/" + path
	}
	fd, err := unix.Open("/", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	fail := func(err error) (int, error) { unix.Close(fd); return -1, err }
	checkParent := func() error {
		var st unix.Stat_t
		if err := unix.Fstat(fd, &st); err != nil {
			return err
		}
		if st.Uid != 0 && st.Uid != uint32(os.Geteuid()) || st.Mode&0022 != 0 {
			return errors.New("untrusted runtime path ancestor")
		}
		return nil
	}
	if err := checkParent(); err != nil {
		return fail(err)
	}
	parts := strings.Split(path, "/")
	links := 0
	for len(parts) > 0 {
		part := parts[0]
		parts = parts[1:]
		if part == "" || part == "." {
			continue
		}
		next, err := unix.Openat(fd, part, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return fail(err)
		}
		var st unix.Stat_t
		err = unix.Fstat(next, &st)
		if err != nil {
			unix.Close(next)
			return fail(err)
		}
		if st.Mode&unix.S_IFMT == unix.S_IFLNK {
			links++
			if links > 40 || (st.Uid != 0 && st.Uid != uint32(os.Geteuid())) {
				unix.Close(next)
				return fail(errors.New("untrusted or excessive runtime path symlink"))
			}
			// Read through the pinned symlink, not its potentially replaced name.
			buf := make([]byte, 4096)
			n, err := unix.Readlinkat(next, "", buf)
			unix.Close(next)
			if err != nil {
				return fail(err)
			}
			if n == 0 || n == len(buf) {
				return fail(errors.New("invalid runtime path symlink target"))
			}
			target := string(buf[:n])
			if strings.HasPrefix(target, "/") {
				root, err := unix.Open("/", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
				if err != nil {
					return fail(err)
				}
				unix.Close(fd)
				fd = root
				if err := checkParent(); err != nil {
					return fail(err)
				}
			}
			parts = append(strings.Split(target, "/"), parts...)
			continue
		}
		if st.Mode&unix.S_IFMT != unix.S_IFDIR {
			unix.Close(next)
			return fail(unix.ENOTDIR)
		}
		unix.Close(fd)
		fd = next
		if err := checkParent(); err != nil {
			return fail(err)
		}
	}
	if create {
		if err := unix.Mkdirat(fd, "private", 0700); err != nil && !errors.Is(err, unix.EEXIST) {
			return fail(err)
		}
	}
	next, err := unix.Openat(fd, "private", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return fail(err)
	}
	unix.Close(fd)
	fd = next
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return fail(err)
	}
	if st.Uid != uint32(os.Geteuid()) || st.Mode&07777 != 0700 {
		return fail(errors.New("untrusted private directory"))
	}
	return fd, nil
}

func statSocket(fd int, name string) (unix.Stat_t, error) {
	var st unix.Stat_t
	err := unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW)
	if err != nil {
		return st, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFSOCK || st.Uid != uint32(os.Geteuid()) {
		return st, errors.New("unsafe socket entry")
	}
	return st, nil
}

func fdPath(fd int, name string) string { return fmt.Sprintf("/proc/self/fd/%d/%s", fd, name) }

// Listen creates a peer-authenticated Unix listener. The lock remains held until Close.
func Listen(runtimePath, socketName string) (net.Listener, error) {
	if !validName(socketName) {
		return nil, errors.New("invalid socket name")
	}
	dir, err := openPrivate(runtimePath, true)
	if err != nil {
		return nil, err
	}
	defer func() {
		if dir >= 0 {
			unix.Close(dir)
		}
	}()
	lock, err := unix.Openat(dir, socketName+".lock", unix.O_RDWR|unix.O_CREAT|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return nil, err
	}
	defer func() {
		if lock >= 0 {
			unix.Close(lock)
		}
	}()
	var ls unix.Stat_t
	if err = unix.Fstat(lock, &ls); err != nil {
		return nil, err
	}
	if ls.Mode&unix.S_IFMT != unix.S_IFREG || ls.Mode&07777 != 0600 || ls.Uid != uint32(os.Geteuid()) || ls.Nlink != 1 {
		return nil, errors.New("unsafe lock file")
	}
	if err = unix.Flock(lock, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return nil, fmt.Errorf("socket lock: %w", err)
	}
	path := fdPath(dir, socketName)
	old, err := statSocket(dir, socketName)
	if err == nil {
		conn, dialErr := net.DialTimeout("unix", path, time.Second)
		if dialErr == nil {
			conn.Close()
			return nil, errors.New("socket already in use")
		}
		if !errors.Is(dialErr, unix.ECONNREFUSED) {
			return nil, fmt.Errorf("cannot verify stale socket: %w", dialErr)
		}
		current, err := statSocket(dir, socketName)
		if err != nil || current.Ino != old.Ino || current.Dev != old.Dev {
			return nil, errors.New("socket changed during stale check")
		}
		if err := unix.Unlinkat(dir, socketName, 0); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, unix.ENOENT) {
		return nil, err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	listener.SetUnlinkOnClose(false)
	st, err := statSocket(dir, socketName)
	if err == nil {
		// Pin the inode so chmod cannot follow a substituted directory entry.
		var socketFD int
		socketFD, err = unix.Openat(dir, socketName, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err == nil {
			var pinned unix.Stat_t
			err = unix.Fstat(socketFD, &pinned)
			if err == nil && (pinned.Dev != st.Dev || pinned.Ino != st.Ino || pinned.Mode&unix.S_IFMT != unix.S_IFSOCK) {
				err = errors.New("socket changed during setup")
			}
			if err == nil {
				err = unix.Chmod(fmt.Sprintf("/proc/self/fd/%d", socketFD), 0600)
			}
			unix.Close(socketFD)
		}
	}
	if err == nil {
		current, statErr := statSocket(dir, socketName)
		if statErr != nil || current.Dev != st.Dev || current.Ino != st.Ino || current.Mode&07777 != 0600 {
			err = errors.New("socket changed during setup")
		}
	}
	if err != nil {
		listener.Close()
		return nil, err
	}
	result := &privateListener{listener: listener, dir: dir, lock: lock, name: socketName, socket: st}
	dir, lock = -1, -1
	return result, nil
}

type privateListener struct {
	listener  *net.UnixListener
	dir, lock int
	name      string
	socket    unix.Stat_t
	once      sync.Once
	closeErr  error
}

func allowedPeer(conn *net.UnixConn) bool {
	raw, err := conn.SyscallConn()
	if err != nil {
		return false
	}
	allowed := false
	if err := raw.Control(func(fd uintptr) {
		cred, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		allowed = err == nil && (cred.Uid == 0 || cred.Uid == uint32(os.Geteuid()))
	}); err != nil {
		return false
	}
	return allowed
}

func (l *privateListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.listener.AcceptUnix()
		if err != nil {
			return nil, err
		}
		if allowedPeer(conn) {
			return conn, nil
		}
		conn.Close()
	}
}

func (l *privateListener) Addr() net.Addr { return l.listener.Addr() }

func (l *privateListener) Close() error {
	l.once.Do(func() {
		l.closeErr = l.listener.Close()
		st, err := statSocket(l.dir, l.name)
		if err == nil && st.Ino == l.socket.Ino && st.Dev == l.socket.Dev {
			if err = unix.Unlinkat(l.dir, l.name, 0); err != nil && l.closeErr == nil {
				l.closeErr = err
			}
		} else if err != nil && !errors.Is(err, unix.ENOENT) && l.closeErr == nil {
			l.closeErr = err
		}
		unix.Close(l.dir)
		unix.Close(l.lock)
	})
	return l.closeErr
}

// NewTransport creates a transport which only connects to the named Unix socket.
// It has no TCP fallback, ignores proxy environment variables and sets no overall
// timeout, so it is safe for long-lived WebSocket and upgrade traffic.
func NewTransport(runtimePath, socketName string) *http.Transport {
	return &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			if !validName(socketName) {
				return nil, errors.New("invalid socket name")
			}
			dir, err := openPrivate(runtimePath, false)
			if err != nil {
				return nil, err
			}
			defer unix.Close(dir)
			st, err := statSocket(dir, socketName)
			if err != nil {
				return nil, err
			}
			if st.Mode&07777 != 0600 {
				return nil, errors.New("unsafe socket mode")
			}
			conn, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "unix", fdPath(dir, socketName))
			if err != nil {
				return nil, err
			}
			unixConn, ok := conn.(*net.UnixConn)
			if !ok || !allowedPeer(unixConn) {
				conn.Close()
				return nil, errors.New("untrusted socket peer")
			}
			return conn, nil
		},
	}
}

// NewClient creates an HTTP client which only connects to the named Unix socket.
func NewClient(runtimePath, socketName string, timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: NewTransport(runtimePath, socketName)}
}

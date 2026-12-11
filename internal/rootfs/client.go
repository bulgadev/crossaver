package rootfs

import (
	"encoding/gob"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/bulgadev/crossaver/internal/vfs"
)

// Client is a vfs.FS over the helper. Names are relative to "/", so a mount
// at /crossaver-root serves /crossaver-root/data/data/... as /data/data/...
type Client struct {
	// Dial starts the helper and returns its connection.
	Dial func() (io.ReadWriteCloser, error)

	mu   sync.Mutex // one call at a time
	conn io.ReadWriteCloser
	enc  *gob.Encoder
	dec  *gob.Decoder
}

// suPaths are where root solutions put su. KernelSU and APatch only show
// it to apps already allowed in their manager.
var suPaths = []string{"/system/bin/su", "/system/xbin/su", "/sbin/su", "/debug_ramdisk/su", "/su/bin/su"}

// SU returns the su binary, or "" on a device without root.
func SU() string {
	for _, p := range suPaths {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	if p, err := exec.LookPath("su"); err == nil {
		return p
	}
	return ""
}

// NewClient starts helper with su on first use. The root manager may ask
// the user to allow it then.
func NewClient(helper string) *Client {
	return &Client{Dial: func() (io.ReadWriteCloser, error) {
		su := SU()
		if su == "" {
			return nil, errors.New("this device isn't rooted")
		}
		cmd := exec.Command(su, "-c", "'"+strings.ReplaceAll(helper, "'", `'\''`)+"'")
		return startPipe(cmd)
	}}
}

type pipe struct {
	io.Reader
	io.WriteCloser
	cmd    *exec.Cmd
	stderr *tail
}

func (p *pipe) Close() error {
	p.WriteCloser.Close()
	done := make(chan struct{})
	go func() { p.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		p.cmd.Process.Kill()
		<-done
	}
	return nil
}

// why says how the helper ended, from what su or the helper printed, once
// Close has returned.
func (p *pipe) why() string {
	if msg := strings.TrimSpace(p.stderr.String()); msg != "" {
		return msg
	}
	if st := p.cmd.ProcessState; st != nil && !st.Success() {
		return st.String()
	}
	return ""
}

// tail keeps the last bytes written to it.
type tail struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tail) Write(b []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, b...)
	if len(t.buf) > 512 {
		t.buf = t.buf[len(t.buf)-512:]
	}
	return len(b), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}

func startPipe(cmd *exec.Cmd) (io.ReadWriteCloser, error) {
	stderr := &tail{}
	cmd.Stderr = stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &pipe{Reader: out, WriteCloser: in, cmd: cmd, stderr: stderr}, nil
}

// errStopped means the helper isn't answering: it never started (the
// root manager said no) or its session ended.
var errStopped = errors.New("root access was denied, or the root helper stopped")

// call runs one call, starting the helper if it isn't running. If a
// helper from an earlier call turns out to have stopped (Android may kill
// it while the app is in the background), a call that changes nothing is
// tried again with a new one. Other calls cut off half way aren't
// repeated, since they may have happened; the next call starts the helper
// again.
func (c *Client) call(req request) (response, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	reused := c.conn != nil
	res, err := c.try(req)
	if errors.Is(err, errStopped) && reused && readOnly[req.Op] {
		res, err = c.try(req)
	}
	return res, err
}

// readOnly are the calls safe to repeat.
var readOnly = map[string]bool{"Stat": true, "ReadDir": true, "Open": true}

func (c *Client) try(req request) (response, error) {
	if c.conn == nil {
		conn, err := c.Dial()
		if err != nil {
			return response{}, fmt.Errorf("root: %w", err)
		}
		c.conn, c.enc, c.dec = conn, gob.NewEncoder(conn), gob.NewDecoder(conn)
	}
	var res response
	if err := c.enc.Encode(&req); err != nil {
		return res, c.stopped()
	}
	if err := c.dec.Decode(&res); err != nil {
		return res, c.stopped()
	}
	switch res.Err {
	case "":
		return res, nil
	case errNotFound:
		return res, fs.ErrNotExist
	default:
		return res, errors.New(res.Err)
	}
}

// stopped stops the helper after a broken call and says why it ended.
func (c *Client) stopped() error {
	conn := c.conn
	c.stop()
	if p, ok := conn.(interface{ why() string }); ok {
		if why := p.why(); why != "" {
			return fmt.Errorf("%w (%s)", errStopped, why)
		}
	}
	return errStopped
}

func (c *Client) stop() {
	if c.conn != nil {
		c.conn.Close()
		c.conn = nil
	}
}

// Close stops the helper.
func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stop()
}

func abs(name string) string { return path.Join("/", name) }

type fileInfo struct{ Info }

func (i fileInfo) Name() string       { return i.Info.Name }
func (i fileInfo) Size() int64        { return i.Info.Size }
func (i fileInfo) ModTime() time.Time { return i.modTime() }
func (i fileInfo) IsDir() bool        { return i.Dir }
func (i fileInfo) Sys() any           { return nil }
func (i fileInfo) Mode() fs.FileMode {
	if i.Dir {
		return fs.ModeDir | 0o755
	}
	return 0o644
}

func (c *Client) Stat(name string) (fs.FileInfo, error) {
	res, err := c.call(request{Op: "Stat", Path: abs(name)})
	if err != nil {
		return nil, err
	}
	return fileInfo{res.Info}, nil
}

func (c *Client) ReadDir(name string) ([]fs.DirEntry, error) {
	res, err := c.call(request{Op: "ReadDir", Path: abs(name)})
	if err != nil {
		return nil, err
	}
	out := make([]fs.DirEntry, len(res.List))
	for i, inf := range res.List {
		out[i] = fs.FileInfoToDirEntry(fileInfo{inf})
	}
	return out, nil
}

func (c *Client) Open(name string) (io.ReadCloser, error) {
	res, err := c.call(request{Op: "Open", Path: abs(name)})
	if err != nil {
		return nil, err
	}
	return &handle{c: c, h: res.Handle}, nil
}

func (c *Client) Create(name string) (vfs.File, error) {
	res, err := c.call(request{Op: "Create", Path: abs(name)})
	if err != nil {
		return nil, err
	}
	return &handle{c: c, h: res.Handle}, nil
}

func (c *Client) Mkdir(name string) error {
	_, err := c.call(request{Op: "Mkdir", Path: abs(name)})
	return err
}

func (c *Client) Remove(name string) error {
	_, err := c.call(request{Op: "Remove", Path: abs(name)})
	return err
}

func (c *Client) Rename(oldname, newname string) error {
	_, err := c.call(request{Op: "Rename", Path: abs(oldname), To: abs(newname)})
	return err
}

// maxChunk caps one read or write across the pipe.
const maxChunk = 1 << 20

type handle struct {
	c      *Client
	h      int64
	eof    bool
	closed bool
}

func (f *handle) Read(p []byte) (int, error) {
	if f.eof {
		return 0, io.EOF
	}
	if len(p) == 0 {
		return 0, nil
	}
	res, err := f.c.call(request{Op: "Read", Handle: f.h, N: min(len(p), maxChunk)})
	if err != nil {
		return 0, err
	}
	if len(res.Data) == 0 {
		f.eof = true
		return 0, io.EOF
	}
	return copy(p, res.Data), nil
}

func (f *handle) Write(p []byte) (int, error) {
	done := 0
	for done < len(p) {
		n := min(len(p)-done, maxChunk)
		if _, err := f.c.call(request{Op: "Write", Handle: f.h, Data: p[done : done+n]}); err != nil {
			return done, err
		}
		done += n
	}
	return done, nil
}

func (f *handle) Sync() error {
	_, err := f.c.call(request{Op: "Sync", Handle: f.h})
	return err
}

func (f *handle) Close() error {
	if f.closed {
		return nil
	}
	f.closed = true
	_, err := f.c.call(request{Op: "Close", Handle: f.h})
	return err
}

package toolcatalog

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

const maxCommandOutput = 64 << 10

// limitedBuffer keeps at most limit bytes of child output and remembers that
// the rest was dropped, so a chatty tool cannot exhaust server memory.
type limitedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.limit <= 0 {
		b.limit = maxCommandOutput
	}
	if b.buf.Len() >= b.limit {
		b.truncated = true
		return len(p), nil
	}
	remain := b.limit - b.buf.Len()
	if len(p) > remain {
		b.buf.Write(p[:remain])
		b.truncated = true
	} else {
		b.buf.Write(p)
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	text := strings.TrimSpace(b.buf.String())
	if b.truncated {
		text += "…"
	}
	return text
}

// runCommand executes a fixed argv (never a shell string) in dir with an
// optional timeout, inherited environment (or env when non-nil), process-group
// cancellation and bounded combined output.
func runCommand(ctx context.Context, dir string, timeout time.Duration, env []string, name string, args ...string) (string, error) {
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, name, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	if len(env) > 0 {
		cmd.Env = env
	}
	configureProcessGroup(cmd)
	cmd.WaitDelay = 3 * time.Second
	out := &limitedBuffer{limit: maxCommandOutput}
	cmd.Stdout = out
	cmd.Stderr = out
	err := cmd.Run()
	text := out.String()
	if err == nil {
		return text, nil
	}
	switch ctx.Err() {
	case context.DeadlineExceeded:
		return text, fmt.Errorf("%s timed out after %s", name, timeout)
	case context.Canceled:
		return text, fmt.Errorf("%s canceled", name)
	}
	if text != "" {
		return text, fmt.Errorf("%s failed: %v: %s", name, err, text)
	}
	return text, fmt.Errorf("%s failed: %w", name, err)
}

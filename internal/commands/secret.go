package commands

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/muesli/cancelreader"
	"golang.org/x/term"
)

const maxSecretSize = 64 << 10

func (a App) readSecret(ctx context.Context, prompt string) (string, error) {
	in := a.in
	if file, ok := in.(*os.File); ok {
		fd := int(file.Fd())
		tty := term.IsTerminal(fd)
		info, err := file.Stat()
		if err != nil {
			return "", errors.New("cannot inspect stdin")
		}
		if tty || info.Mode()&os.ModeNamedPipe != 0 {
			reader, err := cancelreader.NewReader(file)
			if err != nil {
				return "", errors.New("cannot prepare credential input")
			}
			defer func() { _ = reader.Close() }()
			stop := context.AfterFunc(ctx, func() { reader.Cancel() })
			defer stop()
			in = reader
		}
		if tty {
			return readHidden(fd, in, a.diagnostics, prompt)
		}
	}
	data, err := io.ReadAll(io.LimitReader(in, maxSecretSize+3))
	if errors.Is(err, cancelreader.ErrCanceled) {
		return "", context.Canceled
	}
	if err != nil {
		return "", errors.New("cannot read credentials from stdin")
	}
	line, newline := strings.CutSuffix(string(data), "\n")
	if newline {
		line = strings.TrimSuffix(line, "\r")
	}
	if len(line) > maxSecretSize {
		return "", errors.New("credentials exceed 64 KiB")
	}
	return line, nil
}

// Canonical terminal input can silently truncate a split cookie at 4095 bytes.
// Use raw mode so long pastes and Ctrl+C both work with echo disabled.
func readHidden(fd int, in io.Reader, diagnostics io.Writer, prompt string) (string, error) {
	state, err := term.MakeRaw(fd)
	if err != nil {
		return "", errors.New("cannot disable terminal echo")
	}
	defer func() {
		_ = term.Restore(fd, state)
		_, _ = fmt.Fprintln(diagnostics)
	}()
	if _, err := fmt.Fprint(diagnostics, prompt); err != nil {
		return "", errors.New("cannot display credential prompt")
	}
	reader := bufio.NewReader(in)
	var line []byte
	var overflow bool
	for {
		b, err := reader.ReadByte()
		if errors.Is(err, cancelreader.ErrCanceled) {
			return "", context.Canceled
		}
		if err != nil {
			return "", errors.New("cannot read credentials from terminal")
		}
		switch b {
		case 3, 4: // Ctrl+C or Ctrl+D
			return "", context.Canceled
		case '\r', '\n':
			if overflow {
				return "", errors.New("credentials exceed 64 KiB")
			}
			return string(line), nil
		case '\b', 127:
			if len(line) > 0 {
				line = line[:len(line)-1]
			}
		default:
			if len(line) == maxSecretSize {
				// Drain the rest of the paste before returning control to the shell.
				overflow = true
				continue
			}
			line = append(line, b)
		}
	}
}

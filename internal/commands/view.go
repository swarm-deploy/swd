package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/swarm-deploy/swd/internal/console"
	"github.com/swarm-deploy/swd/internal/session"
)

func viewFlags(extra ...cli.Flag) []cli.Flag {
	return append([]cli.Flag{
		contextFlag(),
		&cli.StringFlag{
			Name: "output", Aliases: []string{"o"}, Value: "table", OnlyOnce: true,
			Usage: "Output format: table or json",
			Validator: func(v string) error {
				if v != "table" && v != "json" {
					return errors.New("expected table or json")
				}
				return nil
			},
		},
		&cli.BoolFlag{Name: "watch", Aliases: []string{"w"}, Usage: "Refresh every 3 seconds until interrupted (one JSON object per line with -o json)"},
		&cli.BoolFlag{Name: "no-trunc", Usage: "Show full identifiers, images and messages in tables"},
	}, extra...)
}

func filterFlag(name, usage string) cli.Flag {
	return &cli.StringFlag{Name: name, Usage: usage, OnlyOnce: true, Validator: func(v string) error {
		if strings.TrimSpace(v) == "" {
			return errors.New("empty filter")
		}
		return nil
	}}
}

// view keeps a single login for all snapshots. A slow request never overlaps the next one.
func view[T any](a App, fetch func(context.Context, *session.Session, *cli.Command) (T, error), render func(*table, T)) cli.ActionFunc {
	return func(ctx context.Context, cmd *cli.Command) error {
		s, err := a.sessions.Open(cmd.String("context"))
		if err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
		defer stop()
		// Restore the default interrupt action on cancellation, even if stdout is blocked.
		unregister := context.AfterFunc(ctx, stop)
		defer unregister()
		watch := cmd.Bool("watch")
		for {
			result, err := fetch(ctx, s, cmd)
			if err != nil {
				return s.Diagnostic(err)
			}
			if cmd.String("output") == "json" {
				err = json.NewEncoder(cmd.Writer).Encode(result)
			} else {
				t := &table{full: cmd.Bool("no-trunc"), now: time.Now()}
				if watch && a.tty {
					t.buf.WriteString("\x1b[H\x1b[2J")
				}
				t.w = tabwriter.NewWriter(&t.buf, 0, 0, 2, ' ', 0)
				render(t, result)
				if err := t.w.Flush(); err != nil {
					return err
				}
				_, err = io.WriteString(cmd.Writer, t.buf.String())
			}
			if err != nil || !watch {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(3 * time.Second):
			}
		}
	}
}

type table struct {
	buf  strings.Builder
	w    *tabwriter.Writer
	now  time.Time
	full bool
}

var cellWhitespace = strings.NewReplacer("\n", " ", "\t", " ")

func (t *table) row(fields ...string) {
	for i, v := range fields {
		v = cellWhitespace.Replace(console.Plain(v))
		if v == "" {
			v = "-"
		}
		fields[i] = v
	}
	_, _ = fmt.Fprintln(t.w, strings.Join(fields, "\t"))
}

func (t *table) section(name string) {
	t.row()
	t.row(name)
}

func (t *table) clip(s string, n int) string {
	if t.full || len(s) <= n {
		return s
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func (t *table) shortID(s string, n int) string {
	if t.full || len(s) <= n {
		return s
	}
	return s[:n]
}

func (t *table) age(at time.Time) string {
	if at.IsZero() {
		return "-"
	}
	elapsed := max(0, t.now.Sub(at))
	if elapsed >= 24*time.Hour {
		return fmt.Sprintf("%dd ago", elapsed/(24*time.Hour))
	}
	return elapsed.Truncate(time.Second).String() + " ago"
}

func (t *table) duration(ms *int64, started time.Time, status string) string {
	if ms != nil {
		return (time.Duration(*ms) * time.Millisecond).String()
	}
	if status == "running" && !started.IsZero() {
		return max(0, t.now.Sub(started)).Truncate(time.Second).String()
	}
	return "-"
}

package commands

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/swarm-deploy/swd/internal/session"
)

func (a App) deploymentCommand() *cli.Command {
	return &cli.Command{
		Name:  "deployment",
		Usage: "Inspect GitOps deployment history",
		Commands: []*cli.Command{
			{
				Name:    "list",
				Aliases: []string{"ls"},
				Usage:   "List deployments, newest first",
				Flags: deploymentFlags(&cli.IntFlag{
					Name: "limit", Value: 20, OnlyOnce: true,
					Usage: "Number of deployments (1-100)",
					Validator: func(v int) error {
						if v < 1 || v > 100 {
							return errors.New("expected a limit from 1 to 100")
						}
						return nil
					},
				}),
				Action: view(a, func(ctx context.Context, s *session.Session, c *cli.Command) (session.DeploymentList, error) {
					return s.Deployments(ctx, c.String("stack"), c.String("service"), c.Int("limit"))
				}, renderDeployments),
			},
			{
				Name:      "show",
				Usage:     "Show stages, changes and attempts by full deployment ID or --latest",
				ArgsUsage: "ID | --latest [--stack NAME] [--service NAME]",
				Flags:     deploymentFlags(&cli.BoolFlag{Name: "latest", Usage: "Resolve the newest match on each refresh"}),
				ArgValidator: func(ctx context.Context, c *cli.Command) error {
					if c.Bool("latest") {
						return noArgs(ctx, c)
					}
					if c.IsSet("stack") || c.IsSet("service") {
						return usageError(c)
					}
					return oneArg(ctx, c)
				},
				Action: view(a, func(ctx context.Context, s *session.Session, c *cli.Command) (session.Deployment, error) {
					return s.Deployment(ctx, c.Args().First(), c.String("stack"), c.String("service"))
				}, renderDeployment),
			},
		},
	}
}

func deploymentFlags(extra cli.Flag) []cli.Flag {
	return viewFlags(filterFlag("stack", "Exact stack name"), filterFlag("service", "Service name targeted by any attempt"), extra)
}

func renderDeployments(t *table, page session.DeploymentList) {
	t.row("ID", "STACK", "STATUS", "COMMIT", "ATTEMPTS", "STARTED", "DURATION")
	for _, d := range page.Deployments {
		t.row(d.ID, d.Stack, d.Status, t.shortID(d.Commit, 8), strconv.Itoa(d.AttemptCount), t.age(d.StartedAt), t.duration(d.DurationMS, d.StartedAt, d.Status))
	}
}

func (t *table) changeValue(value *string) string {
	if value == nil {
		return "-"
	}
	if *value == "" {
		return `""`
	}
	return t.clip(*value, 50)
}

func renderDeployment(t *table, d session.Deployment) {
	t.row("Deployment", d.ID)
	t.row("Stack", d.Stack)
	t.row("Commit", t.shortID(d.Commit, 8))
	t.row("Status", d.Status)
	t.row("Phase", d.Phase)
	t.row("Started", d.StartedAt.Local().Format("2006-01-02 15:04:05 MST"))
	t.row("Duration", t.duration(d.DurationMS, d.StartedAt, d.Status))
	if d.Reason != "" {
		t.row("Reason", t.clip(d.Reason, 120))
	}
	if d.Diagnostic != "" {
		t.row("Diagnostic", t.clip(d.Diagnostic, 120))
	}
	if len(d.Skipped) > 0 {
		t.row("Skipped", strings.Join(d.Skipped, ", "))
	}
	t.section("Stages")
	t.row("Apply", d.Apply)
	t.row("Verification", d.Verification)
	t.row("Cleanup", d.Cleanup)
	t.section("Changes")
	switch {
	case !d.DiffAvailable:
		t.row("Unavailable")
	case len(d.Changes) == 0:
		t.row("None")
	default:
		for _, c := range d.Changes {
			values := "[redacted]"
			if !c.Redacted {
				values = t.changeValue(c.Before) + " → " + t.changeValue(c.After)
			}
			t.row(c.Operation, c.Type+" "+c.Name+"."+c.Field, values)
		}
	}
	t.section("Attempts")
	for _, attempt := range d.Attempts {
		t.row("#"+strconv.Itoa(attempt.Number), strings.Join([]string{
			attempt.Status, attempt.Phase, t.duration(attempt.DurationMS, attempt.StartedAt, attempt.Status),
		}, " · "))
		if attempt.Reason != "" {
			t.row("  Reason", t.clip(attempt.Reason, 120))
		}
		if attempt.Diagnostic != "" {
			t.row("  Diagnostic", t.clip(attempt.Diagnostic, 120))
		}
		for _, job := range attempt.InitJobs {
			t.row("  Init job", job.Service+"/"+job.Name+" · "+job.Status)
		}
		if len(attempt.Skipped) > 0 {
			t.row("  Skipped", strings.Join(attempt.Skipped, ", "))
		}
	}
}

package commands

import (
	"cmp"
	"context"
	"fmt"
	"strconv"

	"github.com/urfave/cli/v3"

	"github.com/swarm-deploy/swd/internal/session"
)

func (a App) serviceCommand() *cli.Command {
	return &cli.Command{
		Name:  "service",
		Usage: "Inspect live Docker Swarm services",
		Commands: []*cli.Command{
			{
				Name:    "list",
				Aliases: []string{"ls"},
				Usage:   "List live services, including those outside GitOps",
				Flags: viewFlags(
					filterFlag("stack", "Exact stack name"),
					filterFlag("node", "Services with tasks assigned to this Swarm node ID"),
					&cli.BoolFlag{Name: "under-replicated", Usage: "Only replicated and global services with fewer running than desired tasks"},
				),
				Action: view(a, func(ctx context.Context, s *session.Session, c *cli.Command) (session.ServiceList, error) {
					return s.Services(ctx, c.String("stack"), c.String("node"), c.Bool("under-replicated"))
				}, renderServices),
			},
			{
				Name:         "ps",
				Usage:        "List current and recent tasks by full Docker service name or ID",
				ArgsUsage:    "NAME_OR_ID",
				Flags:        viewFlags(),
				ArgValidator: oneArg,
				Action: view(a, func(ctx context.Context, s *session.Session, c *cli.Command) (session.TaskList, error) {
					return s.Tasks(ctx, c.Args().First())
				}, renderTasks),
			},
			{
				Name:         "show",
				Usage:        "Show runtime, GitOps status and last deployment by full Docker service name or ID",
				ArgsUsage:    "NAME_OR_ID",
				Flags:        viewFlags(),
				ArgValidator: oneArg,
				Action: view(a, func(ctx context.Context, s *session.Session, c *cli.Command) (session.ServiceDetails, error) {
					return s.Service(ctx, c.Args().First())
				}, renderService),
			},
		},
	}
}

func replicas(v session.Service) string {
	return fmt.Sprintf("%d/%d", *v.Replicas.Running, *v.Replicas.Desired)
}

func renderServices(t *table, list session.ServiceList) {
	t.row("NAME", "MODE", "REPLICAS", "IMAGE", "UPDATED")
	for _, v := range list.Services {
		t.row(v.FullName, v.Mode, replicas(v), t.clip(v.Image, 48), t.age(v.UpdatedAt))
	}
}

func renderTasks(t *table, list session.TaskList) {
	t.row("ID", "SLOT", "NODE", "DESIRED", "CURRENT", "AGE", "ERROR")
	for _, task := range list.Tasks {
		var age, slot string
		if task.CreatedAt != nil {
			age = t.age(*task.CreatedAt)
		}
		if task.Slot > 0 {
			slot = strconv.FormatInt(task.Slot, 10)
		}
		t.row(t.shortID(task.ID, 12), slot, cmp.Or(task.NodeName, task.Node), task.Desired, task.Current, age, t.clip(task.Error, 80))
	}
}

func renderService(t *table, d session.ServiceDetails) {
	v := d.Service
	t.row("Name", v.FullName)
	t.row("ID", v.ID)
	t.row("Stack", v.Stack)
	t.row("Mode", v.Mode)
	t.row("Spec image", t.clip(v.Image, 64))
	t.row("Replicas", replicas(v))
	if v.Configured != nil {
		t.row("Configured", strconv.FormatInt(*v.Configured, 10))
	}
	t.row("Updated", t.age(v.UpdatedAt))
	if v.Stack != "" {
		t.section("GitOps")
		if g := d.GitOps; g != nil {
			t.row("Managed", strconv.FormatBool(g.Managed))
			t.row("Sync", g.Sync)
			if g.Error != "" {
				t.row("Error", t.clip(g.Error, 120))
			}
		} else {
			t.row("No catalog entry")
		}
		t.section("Last deployment")
		if last := d.Last; last != nil {
			t.row("ID", last.ID)
			t.row("Status", last.Status)
			t.row("Commit", t.shortID(last.Commit, 8))
			t.row("Started", t.age(last.CreatedAt))
		} else {
			t.row("None")
		}
	}
	t.section("Tasks")
	renderTasks(t, d.TaskList)
}

package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/railclient"
)

func runPermissions(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	if len(args) > 0 && args[0] == "list" {
		args = args[1:]
	}
	fs := flag.NewFlagSet("permissions list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cli, err := makeClient(opts)
	if err != nil {
		return err
	}
	res, err := cli.ListPermissions(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	for _, p := range res.Permissions {
		kind := "read"
		if p.IsDestructive {
			kind = "write"
		}
		outf(stdout, "%-18s domain=%-10s kind=%-5s %s\n", p.Key, p.Domain, kind, p.Description)
	}
	return nil
}

func runRoles(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	cli, err := makeClient(opts)
	if err != nil {
		return err
	}
	switch args[0] {
	case "list":
		return runRolesList(ctx, cli, opts, args[1:], stdout, stderr)
	case "get":
		return runRolesGet(ctx, cli, opts, args[1:], stdout, stderr)
	case "create":
		return runRolesCreate(ctx, cli, opts, args[1:], stdout, stderr)
	case "update":
		return runRolesUpdate(ctx, cli, opts, args[1:], stdout, stderr)
	case "delete":
		return runRolesDelete(ctx, cli, opts, args[1:], stdout, stderr)
	case "set-permissions":
		return runRolesSetPermissions(ctx, cli, opts, args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown roles subcommand %q (expected: list|get|create|update|delete|set-permissions)", args[0])
	}
}

func runRolesList(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("roles list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	res, err := cli.ListRoles(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	for _, r := range res.Roles {
		outf(stdout, "%-36s %-18s name=%-16s rank=%-3d system=%-5v users=%-3d perms=%d\n",
			r.ID, r.Slug, r.Name, r.Rank, r.IsSystem, r.UserCount, len(r.Permissions))
	}
	return nil
}

func runRolesGet(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("roles get", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mergerail roles get <id> [--json]")
	}
	id := strings.TrimSpace(fs.Arg(0))
	role, err := cli.GetRole(ctx, id)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, role)
	}
	outf(stdout, "Role %s (%s): name=%s rank=%d system=%v users=%d\nPermissions: %s\n",
		role.ID, role.Slug, role.Name, role.Rank, role.IsSystem, role.UserCount, strings.Join(role.Permissions, ", "))
	return nil
}

func runRolesCreate(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("roles create", flag.ContinueOnError)
	fs.SetOutput(stderr)
	slug := fs.String("slug", "", "Lowercase role slug")
	name := fs.String("name", "", "Display name")
	desc := fs.String("description", "", "Optional description")
	rank := fs.Int("rank", 15, "Hierarchy rank (0..1000)")
	permsCSV := fs.String("permissions", "", "Comma-separated capability keys")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*slug) == "" || strings.TrimSpace(*name) == "" {
		return fmt.Errorf("--slug and --name are required")
	}
	req := generated.CreateRoleRequest{
		Slug: strings.TrimSpace(*slug),
		Name: strings.TrimSpace(*name),
		Rank: rank,
	}
	if strings.TrimSpace(*desc) != "" {
		d := strings.TrimSpace(*desc)
		req.Description = &d
	}
	if strings.TrimSpace(*permsCSV) != "" {
		p := splitCSV(*permsCSV)
		req.Permissions = &p
	}
	created, err := cli.CreateRole(ctx, req)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, created)
	}
	outf(stdout, "Created role %s (%s, name=%s, rank=%d, perms=%d)\n",
		created.ID, created.Slug, created.Name, created.Rank, len(created.Permissions))
	return nil
}

func runRolesUpdate(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("roles update", flag.ContinueOnError)
	fs.SetOutput(stderr)
	slug := fs.String("slug", "", "Updated slug (custom roles only)")
	name := fs.String("name", "", "Updated display name")
	desc := fs.String("description", "", "Updated description")
	rank := fs.Int("rank", 0, "Updated hierarchy rank")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mergerail roles update <id> [--slug SLUG] [--name NAME] [--description DESC] [--rank N] [--json]")
	}
	id := strings.TrimSpace(fs.Arg(0))
	visited := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })
	req := generated.UpdateRoleRequest{}
	if visited["slug"] {
		v := strings.TrimSpace(*slug)
		req.Slug = &v
	}
	if visited["name"] {
		v := strings.TrimSpace(*name)
		req.Name = &v
	}
	if visited["description"] {
		v := strings.TrimSpace(*desc)
		req.Description = &v
	}
	if visited["rank"] {
		v := *rank
		req.Rank = &v
	}
	updated, err := cli.UpdateRole(ctx, id, req)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, updated)
	}
	outf(stdout, "Updated role %s (%s, name=%s, rank=%d)\n", updated.ID, updated.Slug, updated.Name, updated.Rank)
	return nil
}

func runRolesDelete(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("roles delete", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mergerail roles delete <id> [--json]")
	}
	id := strings.TrimSpace(fs.Arg(0))
	res, err := cli.DeleteRole(ctx, id)
	if err != nil {
		return err
	}
	return outputAction(stdout, *asJSON, res)
}

func runRolesSetPermissions(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("roles set-permissions", flag.ContinueOnError)
	fs.SetOutput(stderr)
	permsCSV := fs.String("permissions", "", "Comma-separated replacement capability keys")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mergerail roles set-permissions <id> --permissions <cap1,cap2,...> [--json]")
	}
	id := strings.TrimSpace(fs.Arg(0))
	perms := []string{}
	if strings.TrimSpace(*permsCSV) != "" {
		perms = splitCSV(*permsCSV)
	}
	updated, err := cli.SetRolePermissions(ctx, id, generated.SetRolePermissionsRequest{Permissions: perms})
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, updated)
	}
	outf(stdout, "Updated permissions for role %s (%s): %s\n", updated.ID, updated.Slug, strings.Join(updated.Permissions, ", "))
	return nil
}

func runUsersGet(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("users get", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mergerail users get <id> [--json]")
	}
	id := strings.TrimSpace(fs.Arg(0))
	u, err := cli.GetUser(ctx, id)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, u)
	}
	outf(stdout, "%-36s %-18s role=%-12s disabled=%-5v source=%s\n",
		u.ID, u.Username, u.Role, u.Disabled, u.Source)
	return nil
}

func runUsersCreate(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("users create", flag.ContinueOnError)
	fs.SetOutput(stderr)
	username := fs.String("username", "", "Unique username")
	displayName := fs.String("display-name", "", "Optional display name")
	email := fs.String("email", "", "Optional email")
	source := fs.String("source", "manual", "User source: manual|gitea_oauth|forgejo_oauth")
	role := fs.String("role", "viewer", "Assigned role slug")
	disabled := fs.Bool("disabled", false, "Create user in disabled state")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*username) == "" {
		return fmt.Errorf("--username is required")
	}
	src := strings.TrimSpace(*source)
	req := generated.CreateUserRequest{
		Username: strings.TrimSpace(*username),
		Role:     strings.TrimSpace(*role),
		Source:   &src,
		Disabled: disabled,
	}
	if strings.TrimSpace(*displayName) != "" {
		dn := strings.TrimSpace(*displayName)
		req.DisplayName = &dn
	}
	if strings.TrimSpace(*email) != "" {
		em := strings.TrimSpace(*email)
		req.Email = &em
	}
	created, err := cli.CreateUser(ctx, req)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, created)
	}
	outf(stdout, "Created user %s (%s): role=%s disabled=%v source=%s\n",
		created.ID, created.Username, created.Role, created.Disabled, created.Source)
	return nil
}

func runUsersDelete(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("users delete", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mergerail users delete <id> [--json]")
	}
	id := strings.TrimSpace(fs.Arg(0))
	res, err := cli.DeleteUser(ctx, id)
	if err != nil {
		return err
	}
	return outputAction(stdout, *asJSON, res)
}

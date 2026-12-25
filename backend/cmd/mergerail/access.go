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

func runUsers(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	cli, err := makeClient(opts)
	if err != nil {
		return err
	}
	switch args[0] {
	case "list":
		return runUsersList(ctx, cli, opts, args[1:], stdout, stderr)
	case "get":
		return runUsersGet(ctx, cli, opts, args[1:], stdout, stderr)
	case "create":
		return runUsersCreate(ctx, cli, opts, args[1:], stdout, stderr)
	case "update":
		return runUsersUpdate(ctx, cli, opts, args[1:], stdout, stderr)
	case "delete":
		return runUsersDelete(ctx, cli, opts, args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown users subcommand %q (expected: list|get|create|update|delete)", args[0])
	}
}

func runUsersList(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("users list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	res, err := cli.ListUsers(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	if len(res.Users) == 0 {
		outln(stdout, "No users found.")
		return nil
	}
	for _, u := range res.Users {
		outf(stdout, "%-36s %-18s role=%-8s disabled=%-5v source=%s\n",
			u.ID, u.Username, u.Role, u.Disabled, u.Source)
	}
	return nil
}

func runUsersUpdate(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("users update", flag.ContinueOnError)
	fs.SetOutput(stderr)
	role := fs.String("role", "", "Role: viewer|operator|admin")
	disabledStr := fs.String("disabled", "", "true|false")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mergerail users update <id> --role <viewer|operator|admin> [--disabled=true|false] [--json]")
	}
	id := strings.TrimSpace(fs.Arg(0))
	if id == "" {
		return fmt.Errorf("invalid user id %q", fs.Arg(0))
	}
	var disabledPtr *bool
	if err := parseOptionalBool(*disabledStr, &disabledPtr); err != nil {
		return fmt.Errorf("--disabled: %w", err)
	}
	roleVal, disabledVal, err := resolveUserUpdateFields(ctx, cli, id, strings.TrimSpace(*role), disabledPtr)
	if err != nil {
		return err
	}
	updated, err := cli.UpdateUser(ctx, id, generated.UpdateUserRequest{
		Role:     roleVal,
		Disabled: disabledVal,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, updated)
	}
	outf(stdout, "Updated user %s (%s): role=%s disabled=%v\n", updated.ID, updated.Username, updated.Role, updated.Disabled)
	return nil
}

func resolveUserUpdateFields(
	ctx context.Context,
	cli *railclient.Client,
	id, roleVal string,
	disabledPtr *bool,
) (string, bool, error) {
	if roleVal == "" && disabledPtr == nil {
		return "", false, fmt.Errorf("at least one of --role or --disabled is required")
	}
	if roleVal != "" && disabledPtr != nil {
		return roleVal, *disabledPtr, nil
	}
	list, err := cli.ListUsers(ctx)
	if err != nil {
		return "", false, err
	}
	for _, u := range list.Users {
		if u.ID != id {
			continue
		}
		if roleVal == "" {
			roleVal = string(u.Role)
		}
		disabledVal := u.Disabled
		if disabledPtr != nil {
			disabledVal = *disabledPtr
		}
		return roleVal, disabledVal, nil
	}
	return "", false, fmt.Errorf("user %s not found", id)
}

func runSessions(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	cli, err := makeClient(opts)
	if err != nil {
		return err
	}
	switch args[0] {
	case "list":
		return runSessionsList(ctx, cli, opts, args[1:], stdout, stderr)
	case "revoke":
		return runSessionsRevoke(ctx, cli, opts, args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown sessions subcommand %q (expected: list|revoke)", args[0])
	}
}

func runSessionsList(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("sessions list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	res, err := cli.ListAuthSessions(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	if len(res.Sessions) == 0 {
		outln(stdout, "No active sessions.")
		return nil
	}
	for _, s := range res.Sessions {
		kind := "web"
		if s.SessionKind != nil && string(*s.SessionKind) != "" {
			kind = string(*s.SessionKind)
		}
		curMark := ""
		if s.Current {
			curMark = " (current)"
		}
		outf(stdout, "%-36s %-16s kind=%-4s ip=%-15s expires=%s%s\n",
			s.FamilyID, s.Username, kind, s.IP, s.ExpiresAt.Format("2006-01-02 15:04:05"), curMark)
	}
	return nil
}

func runSessionsRevoke(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("sessions revoke", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mergerail sessions revoke <family-id> [--json]")
	}
	familyID := strings.TrimSpace(fs.Arg(0))
	if familyID == "" {
		return fmt.Errorf("invalid session family id %q", fs.Arg(0))
	}
	res, err := cli.RevokeAuthSession(ctx, familyID)
	if err != nil {
		return err
	}
	return outputAction(stdout, *asJSON, res)
}

func runTokens(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	cli, err := makeClient(opts)
	if err != nil {
		return err
	}
	switch args[0] {
	case "list":
		return runTokensList(ctx, cli, opts, args[1:], stdout, stderr)
	case "create":
		return runTokensCreate(ctx, cli, opts, args[1:], stdout, stderr)
	case "rotate":
		return runTokensRotate(ctx, cli, opts, args[1:], stdout, stderr)
	case "revoke":
		return runTokensRevoke(ctx, cli, opts, args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown tokens subcommand %q (expected: list|create|rotate|revoke)", args[0])
	}
}

func runTokensList(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("tokens list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	res, err := cli.ListAPITokens(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	for _, t := range res.Tokens {
		status := "active"
		if t.RevokedAt != nil {
			status = "revoked"
		}
		outf(stdout, "%-36s %-24s role=%-8s prefix=%-12s status=%-7s scopes=%v\n",
			t.ID, t.Name, t.Role, t.TokenPrefix, status, t.Scopes)
	}
	return nil
}

func runTokensCreate(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("tokens create", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("name", "", "Token name")
	role := fs.String("role", "viewer", "Role: viewer|operator|admin")
	scopesCSV := fs.String("scopes", "", "Optional comma-separated capability scopes")
	allowedReposCSV := fs.String("allowed-repos", "", "Optional comma-separated owner/repo glob patterns")
	expDays := fs.Int("expires-days", 90, "Expiration in days (0 = never)")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*name) == "" {
		return fmt.Errorf("--name is required")
	}
	req := generated.CreateAPITokenRequest{
		Name: strings.TrimSpace(*name),
		Role: generated.UserRole(strings.TrimSpace(*role)),
	}
	if *expDays > 0 {
		req.ExpiresInDays = expDays
	}
	if strings.TrimSpace(*scopesCSV) != "" {
		sc := splitCSV(*scopesCSV)
		req.Scopes = &sc
	}
	if strings.TrimSpace(*allowedReposCSV) != "" {
		repos := splitCSV(*allowedReposCSV)
		req.AllowedRepos = &repos
	}
	res, err := cli.CreateAPIToken(ctx, req)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	outf(stdout, "Created token %s (%s, role=%s)\nToken (shown once): %s\n", res.Token.ID, res.Token.Name, res.Token.Role, res.PlainToken)
	return nil
}

func runTokensRevoke(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("tokens revoke", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mergerail tokens revoke <id> [--json]")
	}
	id := strings.TrimSpace(fs.Arg(0))
	if id == "" {
		return fmt.Errorf("invalid token id %q", fs.Arg(0))
	}
	res, err := cli.RevokeAPIToken(ctx, id)
	if err != nil {
		return err
	}
	return outputAction(stdout, *asJSON, res)
}

func runPasskeys(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	cli, err := makeClient(opts)
	if err != nil {
		return err
	}
	switch args[0] {
	case "list":
		return runPasskeysList(ctx, cli, opts, args[1:], stdout, stderr)
	case "rename":
		return runPasskeysRename(ctx, cli, opts, args[1:], stdout, stderr)
	case "delete":
		return runPasskeysDelete(ctx, cli, opts, args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown passkeys subcommand %q (expected: list|rename|delete)", args[0])
	}
}

func runPasskeysList(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("passkeys list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	res, err := cli.ListPasskeys(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	if len(res.Passkeys) == 0 {
		outln(stdout, "No passkeys registered.")
		return nil
	}
	for _, pk := range res.Passkeys {
		lastUsed := "never"
		if pk.LastUsedAt != nil {
			lastUsed = pk.LastUsedAt.Format("2006-01-02 15:04:05")
		}
		outf(stdout, "%-36s %-28s user=%-14s synced=%-5v last_used=%s\n",
			pk.ID, pk.Name, pk.Username, pk.BackupState, lastUsed)
	}
	return nil
}

func runPasskeysRename(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("passkeys rename", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("name", "", "New passkey display name (1..80 chars)")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mergerail passkeys rename <id> --name <new-name> [--json]")
	}
	id := strings.TrimSpace(fs.Arg(0))
	if id == "" {
		return fmt.Errorf("invalid passkey id %q", fs.Arg(0))
	}
	if strings.TrimSpace(*name) == "" {
		return fmt.Errorf("--name is required")
	}
	updated, err := cli.RenamePasskey(ctx, id, strings.TrimSpace(*name))
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, updated)
	}
	outf(stdout, "Renamed passkey %s to %q\n", updated.ID, updated.Name)
	return nil
}

func runPasskeysDelete(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("passkeys delete", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mergerail passkeys delete <id> [--json]")
	}
	id := strings.TrimSpace(fs.Arg(0))
	if id == "" {
		return fmt.Errorf("invalid passkey id %q", fs.Arg(0))
	}
	res, err := cli.DeletePasskey(ctx, id)
	if err != nil {
		return err
	}
	return outputAction(stdout, *asJSON, res)
}

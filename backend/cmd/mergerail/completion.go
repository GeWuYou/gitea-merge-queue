package main

import (
	"fmt"
	"io"
	"strings"
)

func runCompletion(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		printCompletionUsage(stdout)
		return nil
	}
	if len(args) > 1 {
		return fmt.Errorf("usage: mergerail completion <bash|zsh|fish|powershell>")
	}
	switch strings.ToLower(strings.TrimSpace(args[0])) {
	case "bash":
		_, err := io.WriteString(stdout, bashCompletionScript)
		return err
	case "zsh":
		_, err := io.WriteString(stdout, zshCompletionScript)
		return err
	case "fish":
		_, err := io.WriteString(stdout, fishCompletionScript)
		return err
	case "powershell", "pwsh":
		_, err := io.WriteString(stdout, powershellCompletionScript)
		return err
	default:
		outf(stderr, "Supported shells: bash, zsh, fish, powershell\n")
		return fmt.Errorf("unsupported shell %q (expected: bash|zsh|fish|powershell)", args[0])
	}
}

func printCompletionUsage(w io.Writer) {
	outln(w, `Generate shell completion scripts for mergerail.

Usage:
  mergerail completion <bash|zsh|fish|powershell>

Examples:
  # Bash (add to ~/.bashrc)
  source <(mergerail completion bash)

  # Zsh (add to ~/.zshrc)
  source <(mergerail completion zsh)

  # Fish
  mergerail completion fish | source

  # PowerShell (add to $PROFILE)
  mergerail completion powershell | Out-String | Invoke-Expression`)
}

const bashCompletionScript = `# bash completion for mergerail
_mergerail_completions() {
  local cur prev cmd
  COMPREPLY=()
  cur="${COMP_WORDS[COMP_CWORD]}"
  prev="${COMP_WORDS[COMP_CWORD-1]}"

  local top_cmds="auth diagnose overview analytics queues repos policy pools events tokens passkeys mcp update upgrade self-update completion version help"

  if [[ ${COMP_CWORD} -eq 1 ]]; then
    COMPREPLY=( $(compgen -W "${top_cmds} --url --token --json --version -v --help -h" -- "${cur}") )
    return 0
  fi

  cmd="${COMP_WORDS[1]}"
  case "${cmd}" in
    auth)
      COMPREPLY=( $(compgen -W "login status logout" -- "${cur}") )
      ;;
    queues)
      COMPREPLY=( $(compgen -W "list history diagnose reconcile-all reconcile pause resume abort-batch retry promote eject" -- "${cur}") )
      ;;
    repos)
      COMPREPLY=( $(compgen -W "list available link unlink sync-labels enable-batch-prereqs" -- "${cur}") )
      ;;
    policy)
      if [[ ${COMP_CWORD} -eq 2 ]]; then
        COMPREPLY=( $(compgen -W "get set repo" -- "${cur}") )
      elif [[ "${COMP_WORDS[2]}" == "repo" ]]; then
        COMPREPLY=( $(compgen -W "list get set delete" -- "${cur}") )
      fi
      ;;
    pools)
      COMPREPLY=( $(compgen -W "list upsert delete" -- "${cur}") )
      ;;
    tokens)
      COMPREPLY=( $(compgen -W "list create revoke" -- "${cur}") )
      ;;
    passkeys)
      COMPREPLY=( $(compgen -W "list delete" -- "${cur}") )
      ;;
    update|upgrade|self-update)
      COMPREPLY=( $(compgen -W "--check --version --channel --force --repo --json --help" -- "${cur}") )
      ;;
    completion)
      COMPREPLY=( $(compgen -W "bash zsh fish powershell" -- "${cur}") )
      ;;
    help)
      COMPREPLY=( $(compgen -W "${top_cmds}" -- "${cur}") )
      ;;
  esac
}
complete -F _mergerail_completions mergerail
`

const zshCompletionScript = `#compdef mergerail

_mergerail() {
  local -a top_commands
  top_commands=(
    'auth:Authenticate CLI via browser OAuth2 or static token'
    'diagnose:Fetch AI-ready diagnostic brief and recommendations'
    'overview:Show queue overview and runner pool utilization'
    'analytics:Show merge queue analytics summary and repo breakdown'
    'queues:Inspect and operate live merge queues'
    'repos:Inspect, link, and manage repositories'
    'policy:Read and update global or per-repo policies'
    'pools:Manage runner concurrency pools'
    'events:List audit events'
    'tokens:Manage static Service API tokens'
    'passkeys:Manage registered passkeys'
    'mcp:Start built-in stdio MCP server'
    'update:Update mergerail CLI to the latest verified release'
    'upgrade:Alias for update'
    'self-update:Alias for update'
    'completion:Generate shell completion script'
    'version:Show build version'
    'help:Show help for mergerail commands'
  )

  _arguments -C \
    '--url[MergeRail server base URL]:url:' \
    '--token[API token]:token:' \
    '--json[Output raw JSON]' \
    '(-v --version)'{-v,--version}'[Show build version]' \
    '(-h --help)'{-h,--help}'[Show help]' \
    '1:command:->cmd' \
    '*::arg:->args'

  case "$state" in
    cmd)
      _describe 'command' top_commands
      ;;
    args)
      case "$line[1]" in
        auth) _values 'subcommand' login status logout ;;
        queues) _values 'subcommand' list history diagnose reconcile-all reconcile pause resume abort-batch retry promote eject ;;
        repos) _values 'subcommand' list available link unlink sync-labels enable-batch-prereqs ;;
        policy) _values 'subcommand' get set repo ;;
        pools) _values 'subcommand' list upsert delete ;;
        tokens) _values 'subcommand' list create revoke ;;
        passkeys) _values 'subcommand' list delete ;;
        update|upgrade|self-update)
          _arguments \
            '--check[Check for updates without installing]' \
            '--version[Install or roll back to specific tag]:tag:' \
            '--channel[Release channel]:channel:(stable beta)' \
            '--force[Reinstall even if already up to date or dev build]' \
            '--repo[GitHub owner/repo]:repo:' \
            '--json[Output JSON]'
          ;;
        completion) _values 'shell' bash zsh fish powershell ;;
      esac
      ;;
  esac
}

compdef _mergerail mergerail
`

const fishCompletionScript = `# fish completion for mergerail
complete -c mergerail -f
set -l top_cmds auth diagnose overview analytics queues repos policy pools events tokens passkeys mcp update upgrade self-update completion version help

complete -c mergerail -n "not __fish_seen_subcommand_from $top_cmds" -a "auth" -d "Authenticate CLI"
complete -c mergerail -n "not __fish_seen_subcommand_from $top_cmds" -a "diagnose" -d "Fetch AI diagnostic brief"
complete -c mergerail -n "not __fish_seen_subcommand_from $top_cmds" -a "overview" -d "Show queue overview"
complete -c mergerail -n "not __fish_seen_subcommand_from $top_cmds" -a "analytics" -d "Show analytics summary"
complete -c mergerail -n "not __fish_seen_subcommand_from $top_cmds" -a "queues" -d "Manage live merge queues"
complete -c mergerail -n "not __fish_seen_subcommand_from $top_cmds" -a "repos" -d "Manage repositories"
complete -c mergerail -n "not __fish_seen_subcommand_from $top_cmds" -a "policy" -d "Manage merge policies"
complete -c mergerail -n "not __fish_seen_subcommand_from $top_cmds" -a "pools" -d "Manage runner pools"
complete -c mergerail -n "not __fish_seen_subcommand_from $top_cmds" -a "events" -d "List audit events"
complete -c mergerail -n "not __fish_seen_subcommand_from $top_cmds" -a "tokens" -d "Manage Service API tokens"
complete -c mergerail -n "not __fish_seen_subcommand_from $top_cmds" -a "passkeys" -d "Manage passkeys"
complete -c mergerail -n "not __fish_seen_subcommand_from $top_cmds" -a "mcp" -d "Start stdio MCP server"
complete -c mergerail -n "not __fish_seen_subcommand_from $top_cmds" -a "update upgrade self-update" -d "Update mergerail CLI"
complete -c mergerail -n "not __fish_seen_subcommand_from $top_cmds" -a "completion" -d "Generate shell completion"
complete -c mergerail -n "not __fish_seen_subcommand_from $top_cmds" -a "version" -d "Show build version"
complete -c mergerail -n "not __fish_seen_subcommand_from $top_cmds" -a "help" -d "Show help"

complete -c mergerail -n "__fish_seen_subcommand_from auth" -a "login status logout"
complete -c mergerail -n "__fish_seen_subcommand_from queues" -a "list history diagnose reconcile-all reconcile pause resume abort-batch retry promote eject"
complete -c mergerail -n "__fish_seen_subcommand_from repos" -a "list available link unlink sync-labels enable-batch-prereqs"
complete -c mergerail -n "__fish_seen_subcommand_from policy" -a "get set repo"
complete -c mergerail -n "__fish_seen_subcommand_from pools" -a "list upsert delete"
complete -c mergerail -n "__fish_seen_subcommand_from tokens" -a "list create revoke"
complete -c mergerail -n "__fish_seen_subcommand_from passkeys" -a "list delete"
complete -c mergerail -n "__fish_seen_subcommand_from completion" -a "bash zsh fish powershell"
complete -c mergerail -n "__fish_seen_subcommand_from update upgrade self-update" -l check -d "Check for updates only"
complete -c mergerail -n "__fish_seen_subcommand_from update upgrade self-update" -l version -r -d "Install specific version"
complete -c mergerail -n "__fish_seen_subcommand_from update upgrade self-update" -l channel -r -a "stable beta" -d "Release channel"
complete -c mergerail -n "__fish_seen_subcommand_from update upgrade self-update" -l force -d "Force reinstall"
complete -c mergerail -n "__fish_seen_subcommand_from update upgrade self-update" -l json -d "Output JSON"
`

const powershellCompletionScript = `# PowerShell completion for mergerail
Register-ArgumentCompleter -Native -CommandName mergerail -ScriptBlock {
    param($wordToComplete, $commandAst, $cursorPosition)
    $tokens = $commandAst.CommandElements | ForEach-Object { $_.Extent.Text }
    $topCmds = @('auth','diagnose','overview','analytics','queues','repos','policy','pools','events','tokens','passkeys','mcp','update','upgrade','self-update','completion','version','help')
    if ($tokens.Count -le 2) {
        $topCmds | Where-Object { $_ -like "$wordToComplete*" } | ForEach-Object {
            [System.Management.Automation.CompletionResult]::new($_, $_, 'ParameterValue', $_)
        }
        return
    }
    $subMap = @{
        'auth'       = @('login','status','logout')
        'queues'     = @('list','history','diagnose','reconcile-all','reconcile','pause','resume','abort-batch','retry','promote','eject')
        'repos'      = @('list','available','link','unlink','sync-labels','enable-batch-prereqs')
        'policy'     = @('get','set','repo')
        'pools'      = @('list','upsert','delete')
        'tokens'     = @('list','create','revoke')
        'passkeys'   = @('list','delete')
        'completion' = @('bash','zsh','fish','powershell')
        'update'     = @('--check','--version','--channel','--force','--repo','--json')
        'upgrade'    = @('--check','--version','--channel','--force','--repo','--json')
        'self-update'= @('--check','--version','--channel','--force','--repo','--json')
    }
    $cmd = $tokens[1]
    if ($subMap.ContainsKey($cmd)) {
        $subMap[$cmd] | Where-Object { $_ -like "$wordToComplete*" } | ForEach-Object {
            [System.Management.Automation.CompletionResult]::new($_, $_, 'ParameterValue', $_)
        }
    }
}
`

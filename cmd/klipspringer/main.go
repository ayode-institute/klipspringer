// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/ayode-institute/klipspringer/internal/app"
	"github.com/ayode-institute/klipspringer/internal/cli"
	"github.com/ayode-institute/klipspringer/internal/configuration"
	"github.com/ayode-institute/klipspringer/internal/guardian"
	"github.com/ayode-institute/klipspringer/internal/launchspec"
	"github.com/ayode-institute/klipspringer/owned"
	"os"
	"os/signal"
	"strconv"
	"syscall"
)

func main() { os.Exit(mainCode(os.Args[1:])) }
func mainCode(argv []string) int {
	syscall.Umask(0077)
	if len(argv) > 0 && argv[0] == "__guardian" {
		if len(argv) < 6 || argv[4] != "--" {
			return 2
		}
		pid, e := strconv.Atoi(argv[1])
		if e != nil {
			return 2
		}
		// Descriptor 3 is a dedicated supervisor-owned lifecycle pipe. Child
		// output must never be interpreted as trusted process-control records.
		control := os.NewFile(3, "guardian-lifecycle")
		if control == nil {
			return 2
		}
		defer control.Close()
		info, err := control.Stat()
		if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
			return 2
		}
		syscall.CloseOnExec(3)
		e = guardian.Run(context.Background(), owned.Identity{PID: pid, TicksSinceBoot: argv[2], BootID: argv[3]}, argv[5:], os.Stdout, os.Stderr, control)
		if e != nil {
			fmt.Fprintln(os.Stderr, "owned process guardian refused")
			return 1
		}
		return 0
	}
	cwd, e := os.Getwd()
	if e != nil {
		return 1
	}
	a, e := cli.Parse(argv, cwd)
	if errors.Is(e, cli.ErrHelp) {
		command := ""
		if len(argv) > 0 {
			command = argv[0]
		}
		fmt.Fprint(os.Stdout, cli.Usage(command))
		return 0
	}
	if e != nil {
		fmt.Fprintln(os.Stderr, "invalid command arguments")
		fmt.Fprint(os.Stderr, cli.Usage(""))
		return 2
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	switch a.String("command") {
	case "env":
		runArgs, runErr := cli.RunConfiguration(a.String("run_config"), cwd)
		if runErr != nil {
			fmt.Fprintln(os.Stderr, "invalid run configuration")
			return 2
		}
		rows, explainErr := app.Explain(runArgs)
		if explainErr != nil {
			fmt.Fprintln(os.Stderr, explainErr)
			return 1
		}
		if a.Bool("json") {
			encoded, _ := json.MarshalIndent(rows, "", "  ")
			fmt.Println(string(encoded))
			return 0
		}
		if err := app.RenderEnv(rows, os.Stdout); err != nil {
			return 1
		}
		return 0
	case "read-configuration":
		var value map[string]any
		value, e = configuration.ReadReferenceFile(ctx, a.String("reference"))
		if e == nil {
			e = json.NewEncoder(os.Stdout).Encode(value)
		}
	case "validate-launch-spec":
		var resolved *launchspec.Resolved
		resolved, e = launchspec.ValidateFile(a.String("file"))
		if e == nil {
			e = json.NewEncoder(os.Stdout).Encode(resolved.Summary())
		}
	case "prepare-coordinator":
		e = app.Prepare(ctx, a)
	case "run":
		e = app.Run(ctx, a)
	case "steer":
		e = app.Steer(ctx, a)
	case "capture":
		e = app.Capture(ctx, a)
	case "collect":
		e = app.Collect(ctx, a)
	case "replay":
		e = app.Replay(ctx, a)
	default:
		e = app.ErrOperation
	}
	if e != nil {
		fmt.Fprintln(os.Stderr, string(app.Redactor(a.String("redact_env")).Bytes([]byte(e.Error()))))
		return 1
	}
	return 0
}

package cron

import (
	"context"
	"errors"
	"slices"
	"testing"

	"davish/internal/apperr"
	"davish/internal/audit"
	"davish/internal/conn"
	"davish/internal/shellx"
)

func TestJobLine(t *testing.T) {
	tests := []struct {
		sched, cmd, want string
		ok               bool
	}{
		{"*/5  *  * * *", " /usr/bin/backup.sh  --all ", "*/5 * * * * /usr/bin/backup.sh  --all", true},
		{"@daily", "date +\\%F >> /tmp/d", "@daily date +\\%F >> /tmp/d", true},
		{"61 * * * *", "x", "", false},
		{"* * * * *", "", "", false},
		{"* * * * *", "echo a\n* * * * * rm -rf ~", "", false},
		{"* * * * *", "echo a\rb", "", false},
	}
	for _, tt := range tests {
		got, err := jobLine(tt.sched, tt.cmd)
		if (err == nil) != tt.ok || got != tt.want {
			t.Errorf("jobLine(%q, %q) = %q, %v", tt.sched, tt.cmd, got, err)
		}
	}
}

func TestFindJob(t *testing.T) {
	cur := "MAILTO=x\n0 3 * * * a\n#5 * * * * b\n"
	id := lineID(SourceUser, 3, "#5 * * * * b")
	if i, err := findJob(cur, SourceUser, id); err != nil || i != 2 {
		t.Errorf("findJob = %d, %v", i, err)
	}
	// Same line number, other content: changed meanwhile.
	if _, err := findJob("MAILTO=x\n0 3 * * * a\n#5 * * * * c\n", SourceUser, id); err == nil {
		t.Error("changed line found")
	}
}

func TestParseRuns(t *testing.T) {
	out := "2026-10-27T16:00:01+00:00 h CRON[100]: (tester) CMD (/usr/bin/backup.sh)\n" +
		"2026-10-27T16:00:01+00:00 h CRON[101]: (root) CMD (cd / && run-parts --report /etc/cron.hourly)\n" +
		"2026-10-27T16:05:01+00:00 h CRON[102]: (tester) CMD (/usr/bin/backup.sh)\n" +
		"2026-10-27T16:05:01+00:00 h CRON[103]: (tester) CMD (/usr/bin/backup.sh --other)\n"
	r := parseRuns(out, "", " /usr/bin/backup.sh ")
	if len(r.Lines) != 2 || r.Restricted {
		t.Errorf("runs = %+v", r)
	}
	r = parseRuns("-- No entries --\n", "No journal files were opened due to insufficient permissions.\n", "x")
	if !r.Restricted || len(r.Lines) != 0 {
		t.Errorf("restricted = %+v", r)
	}
}

type panelCronFixture struct {
	t           *testing.T
	current     string
	writes      int
	writeResult audit.Result
}

func (f *panelCronFixture) RunPrivileged(_ context.Context, _, _ string, cmd shellx.Command, privilege conn.ExecPrivilege, stdin []byte) (audit.Result, error) {
	f.t.Helper()
	if privilege != conn.RootCrontab {
		f.t.Fatalf("unexpected privilege %q", privilege)
	}
	switch {
	case slices.Equal(cmd.Args(), []string{"crontab", "-u", "root", "-l"}):
		return audit.Result{Stdout: []byte(f.current)}, nil
	case slices.Equal(cmd.Args(), []string{"crontab", "-u", "root", "-"}):
		f.writes++
		if f.writeResult.Exit == 0 {
			f.current = string(stdin)
		}
		return f.writeResult, nil
	default:
		f.t.Fatalf("unexpected privileged argv %q", cmd.Args())
		return audit.Result{}, nil
	}
}

func TestPanelRootCronWritesTheConfirmedTableOnce(t *testing.T) {
	fixture := &panelCronFixture{t: t, current: "@daily /bin/true\n"}
	service := New(nil, nil)
	service.UsePanelSudo(fixture)
	change := Change{Source: SourceRoot, Op: OpAdd, Schedule: "@hourly", Command: "/bin/false"}
	plan, err := service.Plan(t.Context(), "panel", change)
	if err != nil {
		t.Fatal(err)
	}
	fixture.current = "@daily /bin/other\n"
	if err = service.Apply(t.Context(), "panel", change, plan); codeOf(err) != "FS_STALE" || fixture.writes != 0 {
		t.Fatalf("a stale plan wrote the crontab: writes=%d, err=%v", fixture.writes, err)
	}
	fixture.current = "@daily /bin/true\n"
	if err = service.Apply(t.Context(), "panel", change, plan); err != nil {
		t.Fatal(err)
	}
	if fixture.writes != 1 || fixture.current != "@daily /bin/true\n@hourly /bin/false\n" {
		t.Fatalf("writes=%d, contents=%q", fixture.writes, fixture.current)
	}
}

func TestPanelRootCronReportsPermissionDeniedOnReplacement(t *testing.T) {
	fixture := &panelCronFixture{
		t: t, current: "@daily /bin/true\n",
		writeResult: audit.Result{Exit: 1, Stderr: []byte("Permission denied")},
	}
	service := New(nil, nil)
	service.UsePanelSudo(fixture)
	change := Change{Source: SourceRoot, Op: OpAdd, Schedule: "@hourly", Command: "/bin/false"}
	plan, err := service.Plan(t.Context(), "panel", change)
	if err != nil {
		t.Fatal(err)
	}
	err = service.Apply(t.Context(), "panel", change, plan)
	var refusal *apperr.Error
	if !errors.As(err, &refusal) || refusal.Code != apperr.FSPermissionDenied || refusal.Message != "cannot replace the crontab" {
		t.Fatalf("unexpected permission error: %v", err)
	}
	if fixture.current != "@daily /bin/true\n" || fixture.writes != 1 {
		t.Fatal("failed replacement changed the installed table")
	}
}

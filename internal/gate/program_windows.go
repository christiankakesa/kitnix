// SPDX-License-Identifier: Apache-2.0

//go:build windows

package gate

import (
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// tree is a program with what it starts: a job object, which each process is in that one of
// them starts. If there is none, as for a program that Windows does not let into it, kill ends
// the program only.
//
// There are two, one in the other. Some programs ask Windows to start another one outside of
// their job, such as an updater, and Git Bash does so for all that it starts. Without the inner
// job, which lets them out, they could not start it at all. And the outer one, which does not,
// has it all the same: kill ends that one.
type tree struct {
	mu     sync.Mutex // Cancel can come while start still works
	job    windows.Handle
	inner  windows.Handle
	in     bool // the program is in the job
	killed bool
}

func newTree(*exec.Cmd) *tree { return new(tree) }

// resumeProcess lets a program run that was started suspended. Microsoft does not document it,
// but every Windows has it. The documented way is to look for the thread of the program among all
// those of the computer, which took 40 ms: a program that only ends took 18 ms before.
var resumeProcess = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtResumeProcess")

// start starts the program without letting it run, and then puts it into the job: else it
// could start another one before that, which would not be in it.
func (t *tree) start(cmd *exec.Cmd) error {
	if cmd.Process != nil {
		return cmd.Start() // which is the error that it was started before
	}
	job, inner, err := newJobs()
	if err != nil {
		return cmd.Start()
	}
	t.mu.Lock()
	t.job, t.inner = job, inner
	t.mu.Unlock()
	waits := resumeProcess.Find() == nil
	if waits {
		if cmd.SysProcAttr == nil {
			cmd.SysProcAttr = new(syscall.SysProcAttr)
		}
		cmd.SysProcAttr.CreationFlags |= windows.CREATE_SUSPENDED
	}
	if err := cmd.Start(); err != nil {
		t.close()
		return err
	}
	var status uintptr
	t.mu.Lock()
	err = cmd.Process.WithHandle(func(program uintptr) {
		t.in = windows.AssignProcessToJobObject(job, windows.Handle(program)) == nil
		if t.in {
			_ = windows.AssignProcessToJobObject(inner, windows.Handle(program)) //nolint:errcheck // the other one is what counts
		}
		if waits {
			status, _, _ = resumeProcess.Call(program) //nolint:errcheck // the status is the error
		}
	})
	killed := t.killed
	t.mu.Unlock()
	if err == nil && status != 0 {
		err = windows.NTStatus(status)
	}
	if err == nil || killed { // Wait says how it ended
		return nil
	}
	_ = cmd.Process.Kill() //nolint:errcheck // it would wait forever
	_ = cmd.Wait()         //nolint:errcheck // the same
	t.close()
	return fmt.Errorf("cannot let the program run: %w", err)
}

func (t *tree) kill(cmd *exec.Cmd) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.killed = true
	if t.in && windows.TerminateJobObject(t.job, 1) == nil { // 1 is what Process.Kill gives
		return nil
	}
	if cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}

// close leaves running what is still in the job.
func (t *tree) close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.job != 0 {
		_ = windows.CloseHandle(t.job)   //nolint:errcheck // nothing to do then
		_ = windows.CloseHandle(t.inner) //nolint:errcheck // the same
	}
	t.job, t.inner, t.in = 0, 0, false
}

// newJobs makes the two jobs of a tree. Nothing is in them yet, and no limit of theirs ends a
// program.
func newJobs() (job, inner windows.Handle, err error) {
	if job, err = windows.CreateJobObject(nil, nil); err != nil {
		return 0, 0, err
	}
	if inner, err = windows.CreateJobObject(nil, nil); err == nil {
		var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK
		_, err = windows.SetInformationJobObject(inner, windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
		if err == nil {
			return job, inner, nil
		}
		_ = windows.CloseHandle(inner) //nolint:errcheck // the other error says more
	}
	_ = windows.CloseHandle(job) //nolint:errcheck // the same
	return 0, 0, err
}

// setBatchLine has cmd run the batch file at path, which can be relative to cmd.Dir. Windows
// starts cmd for it, which takes the file from the command line and not from cmd.Path. In
// quotes, no sign in the path has a meaning but %, for which %cd:~,% stands: a variable that
// is always there, cut to nothing. The outer quotes are removed by cmd. The arguments are
// what they are without this.
func setBatchLine(cmd *exec.Cmd, path string) {
	line := `""` + strings.ReplaceAll(path, "%", "%%cd:~,%") + `"`
	for _, a := range cmd.Args[1:] {
		line += " " + syscall.EscapeArg(a)
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = new(syscall.SysProcAttr)
	}
	cmd.SysProcAttr.CmdLine = line + `"`
}

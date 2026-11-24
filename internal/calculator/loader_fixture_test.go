package calculator

import (
	"os"
	"path/filepath"
)

// A private child denies executable mmap after startup. This exercises the real
// loader's noexec failure path without changing mounts or the parent sandbox.
func (s *runtimeSuite) TestExecutableMappingDenied() {
	path, err := extractPayload(Shared().payload)
	s.Require().NoError(err)
	dir := s.T().TempDir()
	input := filepath.Join(dir, "noexec.c")
	output := filepath.Join(dir, "noexec")
	const source = `
#define _GNU_SOURCE
#include "loader.h"
#include <errno.h>
#include <linux/filter.h>
#include <linux/seccomp.h>
#include <stddef.h>
#include <stdio.h>
#include <sys/mman.h>
#include <sys/prctl.h>
#include <sys/syscall.h>

int main(int argc, char **argv) {
    struct sock_filter filter[] = {
        BPF_STMT(BPF_LD | BPF_W | BPF_ABS, offsetof(struct seccomp_data, nr)),
        BPF_JUMP(BPF_JMP | BPF_JEQ | BPF_K, SYS_mmap, 0, 3),
        BPF_STMT(BPF_LD | BPF_W | BPF_ABS, offsetof(struct seccomp_data, args[2])),
        BPF_JUMP(BPF_JMP | BPF_JSET | BPF_K, PROT_EXEC, 0, 1),
        BPF_STMT(BPF_RET | BPF_K, SECCOMP_RET_ERRNO | EACCES),
        BPF_STMT(BPF_RET | BPF_K, SECCOMP_RET_ALLOW),
    };
    struct sock_fprog program = { sizeof(filter) / sizeof(filter[0]), filter };
    if (prctl(PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0) ||
        prctl(PR_SET_SECCOMP, SECCOMP_MODE_FILTER, &program)) return 2;
    runix_calculator_module *module = NULL;
    char *error = NULL;
    int status = runix_loader_open(argv[1], NULL, &module, &error);
    printf("status=%d: %s\n", status, error ? error : "");
    runix_loader_release(error);
    runix_loader_close(module);
    return status == 1 ? 0 : 1;
}
`
	s.Require().NoError(os.WriteFile(input, []byte(source), 0o600))
	command := s.command("cc", "-I.", input, "loader.c", "-ldl", "-o", output)
	data, err := command.CombinedOutput()
	s.Require().NoError(err, "%s", data)
	s.Require().NoError(os.Chmod(output, 0o700))
	data, err = s.command(output, path).CombinedOutput()
	s.Require().NoError(err, "%s", data)
	s.Contains(string(data), "status=1")
	s.Contains(string(data), "failed to map segment")
	s.T().Log(string(data))
}

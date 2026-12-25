// Disposable Debian test desktop. Keep the Qt release's background HTTP calls offline.
// Require Landlock ABI >= 4 and apply the same restriction to every candidate.
#include <linux/landlock.h>
#include <stdio.h>
#include <sys/prctl.h>
#include <sys/syscall.h>
#include <unistd.h>

int main(int argc, char **argv) {
    if (argc < 2) return 2;
    const struct landlock_ruleset_attr rules = {
        .handled_access_net = LANDLOCK_ACCESS_NET_CONNECT_TCP,
    };
    int fd = syscall(SYS_landlock_create_ruleset, &rules, sizeof(rules), 0);
    if (fd < 0 || prctl(PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0) < 0 ||
        syscall(SYS_landlock_restrict_self, fd, 0) < 0) {
        perror("Cannot restrict outbound TCP");
        return 1;
    }
    close(fd);
    execv(argv[1], &argv[1]);
    perror("Cannot start candidate");
    return 1;
}

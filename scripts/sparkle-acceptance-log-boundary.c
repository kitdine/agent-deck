#include <os/log.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

int main(int argc, char *argv[]) {
    const char *actions = getenv("GITHUB_ACTIONS");
    const char *runner = getenv("RUNNER_ENVIRONMENT");
    if (actions == NULL || strcmp(actions, "true") != 0 ||
        runner == NULL || strcmp(runner, "github-hosted") != 0) {
        fputs("log-boundary: requires a GitHub-hosted Actions runner\n", stderr);
        return 3;
    }
    if (argc != 2 || strlen(argv[1]) != 32 || strspn(argv[1], "0123456789abcdef") != 32) {
        fputs("log-boundary: expected one 32-character lowercase hexadecimal marker\n", stderr);
        return 3;
    }
    os_log_t log = os_log_create("com.kitdine.agentdeck.acceptance", "log-boundary");
    os_log_with_type(log, OS_LOG_TYPE_DEFAULT, "%{public}s", argv[1]);
    return 0;
}

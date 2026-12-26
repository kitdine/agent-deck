// Runner-only diagnostic. Compilation does not exercise Authorization Services.
#import <Foundation/Foundation.h>
#import <Security/Authorization.h>
#import <ServiceManagement/ServiceManagement.h>
#include <stdio.h>
#include <unistd.h>

static void phase(const char *name) {
    printf("begin %s\n", name);
    alarm(8);
}

static void result(const char *name, long status) {
    alarm(0);
    printf("result %s %ld\n", name, status);
}

static void printError(CFErrorRef error) {
    if (error != NULL) {
        fprintf(stderr, "%s\n", [[(__bridge NSError *)error description] UTF8String]);
        CFRelease(error);
    }
}

int main(int argc, const char *argv[]) {
    @autoreleasepool {
        setvbuf(stdout, NULL, _IONBF, 0);
        NSString *hosted = NSProcessInfo.processInfo.environment[@"RUNNER_ENVIRONMENT"];
        NSString *actions = NSProcessInfo.processInfo.environment[@"GITHUB_ACTIONS"];
        if (![hosted isEqual:@"github-hosted"] || ![actions isEqual:@"true"] || geteuid() == 0 || argc != 4) {
            return 3;
        }
        NSString *label = @(argv[1]);
        if (![label hasPrefix:@"com.kitdine.agentdeck.rehearsal-auth."]) {
            return 3;
        }

        AuthorizationRef auth = NULL;
        phase("AuthorizationCreate");
        OSStatus created = AuthorizationCreate(NULL, kAuthorizationEmptyEnvironment, kAuthorizationFlagDefaults, &auth);
        result("AuthorizationCreate", created);
        if (created != errAuthorizationSuccess) {
            return 1;
        }

        AuthorizationItem item = {"com.kitdine.agentdeck.sparkle2-auth", 0, NULL, 0};
        AuthorizationRights rights = {1, &item};
        AuthorizationFlags flags = kAuthorizationFlagExtendRights | kAuthorizationFlagInteractionAllowed;
        phase("AuthorizationCopyRights");
        OSStatus copied = AuthorizationCopyRights(auth, &rights, kAuthorizationEmptyEnvironment, flags, NULL);
        result("AuthorizationCopyRights", copied);
        BOOL submitted = NO;
        if (copied == errAuthorizationSuccess) {
            CFErrorRef error = NULL;
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
            phase("SMJobRemove");
            BOOL removed = SMJobRemove(kSMDomainSystemLaunchd, (__bridge CFStringRef)label, auth, true, &error);
            result("SMJobRemove", removed ? 0 : (error == NULL ? -1 : CFErrorGetCode(error)));
            printError(error);

            NSDictionary *job = @{
                @"Label": label,
                @"ProgramArguments": @[@"/usr/bin/id", @"-u"],
                @"RunAtLoad": @YES,
                @"LaunchOnlyOnce": @YES,
                @"ProcessType": @"Interactive",
                @"StandardOutPath": @(argv[2]),
                @"StandardErrorPath": @(argv[3]),
            };
            error = NULL;
            phase("SMJobSubmit");
            submitted = SMJobSubmit(kSMDomainSystemLaunchd, (__bridge CFDictionaryRef)job, auth, &error);
            result("SMJobSubmit", submitted ? 0 : (error == NULL ? -1 : CFErrorGetCode(error)));
            printError(error);
#pragma clang diagnostic pop
        }

        phase("AuthorizationFree");
        OSStatus freed = AuthorizationFree(auth, kAuthorizationFlagDefaults);
        result("AuthorizationFree", freed);
        return submitted && freed == errAuthorizationSuccess ? 0 : 1;
    }
}

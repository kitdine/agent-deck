import Dispatch
import Foundation

let environment = ProcessInfo.processInfo.environment
guard environment["GITHUB_ACTIONS"] == "true", environment["RUNNER_ENVIRONMENT"] == "github-hosted",
      CommandLine.arguments.count == 2, let name = CommandLine.arguments.last,
      name.range(of: #"^ad-resolver-[0-9a-f]{16}\.example\.com$"#, options: .regularExpression) != nil,
      let url = URL(string: "https://\(name)/")
else {
    FileHandle.standardError.write(Data("resolver control requires a hosted runner and a fresh acceptance hostname\n".utf8))
    exit(3)
}

// Sparkle checks/downloads use foreground URLSession. An HTTP result is not
// evidence here: only the resolver packet attributed to this PID counts.
let configuration = URLSessionConfiguration.ephemeral
configuration.timeoutIntervalForRequest = 6
configuration.timeoutIntervalForResource = 7
configuration.connectionProxyDictionary = [:]
let session = URLSession(configuration: configuration)
let complete = DispatchSemaphore(value: 0)
session.dataTask(with: url) { _, _, _ in complete.signal() }.resume()
_ = complete.wait(timeout: .now() + 8)
session.invalidateAndCancel()

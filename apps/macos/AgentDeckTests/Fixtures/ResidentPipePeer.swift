import Darwin
import Foundation

private let input = FileHandle.standardInput
private let output = FileHandle.standardOutput

private func bytes(_ count: Int) throws -> Data? {
    var result = Data()
    while result.count < count {
        guard let chunk = try input.read(upToCount: count - result.count), !chunk.isEmpty else { return nil }
        result.append(chunk)
    }
    return result
}

private func readFrame() throws -> [String: Any]? {
    guard let header = try bytes(4) else { return nil }
    let length = header.reduce(0) { $0 << 8 | Int($1) }
    guard (1...16_384).contains(length), let frame = try bytes(length) else { exit(21) }
    guard let fields = try JSONSerialization.jsonObject(with: frame) as? [String: Any] else { exit(22) }
    return fields
}

private func send(_ fields: [String: Any]) throws {
    let body = try JSONSerialization.data(withJSONObject: fields, options: [.sortedKeys])
    var length = UInt32(body.count).bigEndian
    try output.write(contentsOf: withUnsafeBytes(of: &length) { Data($0) })
    try output.write(contentsOf: body)
}

private func run() throws {
    guard CommandLine.arguments.count >= 2 else { exit(25) }
    let mode = CommandLine.arguments[1]
    if mode == "fd-sibling" || mode == "fd-sibling-writer" || mode == "fd-eof" {
        let arguments = CommandLine.arguments
        let count = mode == "fd-eof" ? 3 : mode == "fd-sibling" ? 4 : 6
        guard arguments.count == count else { exit(26) }
        for value in arguments[2..<(mode == "fd-eof" ? 3 : 4)] {
            guard let fd = Int32(value) else { exit(26) }
            guard fcntl(fd, F_GETFD) < 0, errno == EBADF else { exit(73) }
        }
        if mode == "fd-sibling-writer" {
            var identity = stat()
            guard fstat(STDERR_FILENO, &identity) == 0, identity.st_mode & S_IFMT == S_IFIFO,
                  fcntl(STDERR_FILENO, F_GETFL) & O_ACCMODE == O_WRONLY,
                  String(identity.st_dev) == arguments[4], String(identity.st_ino) == arguments[5] else { exit(74) }
        }
        try output.write(contentsOf: Data("ready\n".utf8))
        guard try input.read(upToCount: 1)?.isEmpty ?? true else { exit(26) }
        if mode == "fd-eof" { try output.write(contentsOf: Data("eof\n".utf8)) }
        return
    }
    if mode == "hang" { Darwin.signal(SIGTERM, SIG_IGN) }
    guard let greeting = try readFrame(), greeting["type"] as? String == "hello" else { exit(27) }
    var acknowledgement = greeting
    acknowledgement["type"] = "ack"
    if mode == "wrong-root" { acknowledgement["root_identity"] = String(repeating: "0", count: 64) }
    try send(acknowledgement)
    while let request = try readFrame() {
        if request["type"] as? String == "stop" { return }
        guard request["type"] as? String == "request", let id = request["id"] as? UInt64,
              let session = request["session"] as? String, let op = request["op"] as? String else { exit(28) }
        if mode == "hang" { while true { pause() } }
        if mode == "late", id == 1 {
            guard let cancel = try readFrame(), cancel["type"] as? String == "cancel",
                  cancel["id"] as? UInt64 == id, cancel["session"] as? String == session else { exit(29) }
        }
        if mode == "oversize" {
            var length = UInt32(8 * 1024 * 1024 + 1).bigEndian
            try output.write(contentsOf: withUnsafeBytes(of: &length) { Data($0) })
            return
        }
        let result: [String: Any] = [
            "type": "result", "session": session, "id": mode == "wrong-id" ? id + 1 : id,
            "data": ["schema_version": 1, "command": op == "serving" ? "desktop.serving" : "desktop.\(op)",
                     "data": ["request": id], "warnings": [], "partial": false]
        ]
        try send(result)
        if mode == "duplicate" { try send(result) }
    }
}

do { try run() } catch { exit(30) }

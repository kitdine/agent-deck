#!/usr/bin/env python3
"""Proves that the tests of the acceptance's judgement notice when it is weakened.

Each entry changes one criterion in a temporary copy of
sparkle_update_acceptance.py and names the test that must then fail. An entry
counts only when that test reports FAIL: a crash or a test that still passes is
a gap. The unchanged copy must pass every named test first.

Usage: test-sparkle-update-acceptance-mutations.py [ID ...]
"""
import subprocess
import sys
import tempfile
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

SCRIPTS = Path(__file__).resolve().parent
MODULE, TESTS = "sparkle_update_acceptance.py", "test-sparkle-update-acceptance.py"
COPIED = (MODULE, TESTS, "sparkle-update-acceptance-record.md")

FAULTS = "ScenarioTests.test_each_misbehaviour_fails_its_scenario"
FLOWS = "ObservationTests.test_lines_and_flows_that_cannot_be_attributed_are_failures"
PACKETS = "ObservationTests.test_packets_are_attributed_by_process_and_effective_process"
PROXIED = "ScenarioTests.test_a_proxied_lookup_belongs_to_its_effective_process"
LISTED = "ScenarioTests.test_proxied_traffic_without_an_originator_is_listed_whatever_the_result"
CONTROLS = "ControlTests.test_both_controls_are_needed"
CAPTURE = "CaptureTests.test_an_incomplete_or_unreadable_capture_is_never_empty"
LIFETIME = "ScenarioTests.test_each_run_of_the_app_is_a_pid_with_its_own_lifetime"
OBSERVED = "ScenarioTests.test_the_version_registered_before_the_first_launch_is_observed_not_judged"
ORDER = "HandoffTests.test_anything_not_witnessed_or_out_of_order_fails"
CALLS = "HandoffTests.test_cli_results_are_judged_against_the_window"
SCHEMA = "SchemaTests.test_only_a_restored_record_and_the_error_field_pass"
RIGHTS = "AuthorizationTests."

# (id, what is weakened, text, replacement, test that must fail)
MUTATIONS = [
    ("U01", "安装器只看进程名", 'and Path(p["path"]).resolve() in paths', 'and True',
     "ObservationTests.test_unrelated_sparkle_processes_are_neither_evidence_nor_cleanup_targets"),
    ("U02", "按同名进程归属网络流量", '"AgentDeckWidget"}', '"AgentDeckWidget", "Updater", "Autoupdate"}',
     "ObservationTests.test_unrelated_sparkle_processes_are_neither_evidence_nor_cleanup_targets"),
    ("U03", "后台连接失败不核对进程", 'if e["pid"] == pid and url in e["message"]', 'if url in e["message"]', FAULTS),
    ("U04", "后台连接失败不核对端点", 'and url in e["message"]', '', FAULTS),
    ("U05", "手动复用后台失败", 'ctx.connection_failure(manual_start,', 'ctx.connection_failure(start,', FAULTS),
    ("U06", "授权延迟只看请求数", 'lambda: downloads(ctx.feed.since(start)), UPDATE_TIMEOUT, "未验证授权延迟', 'lambda: ctx.count(start)[1], UPDATE_TIMEOUT, "未验证授权延迟', FAULTS),
    ("U07", "已进入安装也算授权延迟", 'ctx.bridge.call("wait", button="Install Update")', 'pass', FAULTS),
    ("U08", "多次检查可拼成授权延迟", 'check(ctx.count(start) == (1, 1), "未验证授权延迟', 'check(True, "未验证授权延迟', FAULTS),
    ("U09", "没有已下载标题也算授权延迟", 'ctx.bridge.call("wait", text="A new version of AgentDeck is ready to install!")', 'pass', FAULTS),
    ("U10", "安装日志仅凭进程名归属", 'if entry["path"] and Path(entry["path"]).resolve() in paths', 'if True',
     "ObservationTests.test_unrelated_sparkle_processes_are_neither_evidence_nor_cleanup_targets"),
    # New connections and their direction.
    ("C01", "只有单独的 SYN 才算新连接", '"S" in flags and "." not in flags if tcp', 'flags == {"S"} if tcp', FLOWS),
    ("C02", "同上，场景级", '"S" in flags and "." not in flags if tcp', 'flags == {"S"} if tcp', FAULTS),
    ("C03", "SYN+ACK 也算新连接", '"S" in flags and "." not in flags if tcp', '"S" in flags if tcp', FLOWS),
    ("C04", "方向未知当作入站", 'if packet["direction"] == "in":', 'if packet["direction"] != "out":', FLOWS),
    ("C05", "同上，场景级", 'if packet["direction"] == "in":', 'if packet["direction"] != "out":', FAULTS),
    ("C06", "方向未知时只看目标端", 'ends = [packet["target"]] if packet["direction"] == "out" else [packet["source"], packet["target"]]',
     'ends = [packet["target"]]', FLOWS),
    ("C07", "场景不再拒绝无归属的新连接", 'check(not ownerless, f"有新连接', 'check(True, f"有新连接', FAULTS),
    ("C08", "场景不再拒绝 App 的非回环目标", 'check(not outside, f"App 或其子进程', 'check(True, f"App 或其子进程', FAULTS),
    ("C09", "App 的非回环包只看新连接", 'if leaves(packet) and owned(', 'if packet["opens"] and leaves(packet) and owned(', FAULTS),
    ("C10", "App 的连接被当作他人的连接", 'if packet["owners"] and not packet["proxy"] and not owned(packet, pids, names):', 'if packet["owners"] and not packet["proxy"]:', FLOWS),
    ("C11", "他人连接的归属不限时间", '<= FLOW_SECONDS for seen', '>= 0 for seen', FLOWS),
    ("C12", "他人连接只按目标匹配", 'return packet["protocol"], frozenset((packet["source"], packet["target"]))', 'return packet["protocol"], packet["target"]', FLOWS),
    ("C13", "DHCP 只看端口", ' and detail.startswith("BOOTP/DHCP, Request")', '', FLOWS),
    ("C14", "DHCPv6 只看端口", ' and detail.startswith("dhcp6 ")', '', FLOWS),
    ("C15", "DHCP 只看目标端口", '(source[1], target[1]) == (68, 67)', 'target[1] == 67', FLOWS),
    ("C16", "DHCPv6 只看目标端口", 'source[1], target[1]) == (546, 547)', 'target[1],) == (547,)', FLOWS),
    ("C17", "他人连接的归并键不含协议", 'return packet["protocol"], frozenset(', 'return frozenset(', FLOWS),
    ("C18", "没有发起者的代理算作他人", 'if packet["owners"] and not packet["proxy"] and', 'if packet["owners"] and', FLOWS),

    # System proxies.
    ("X01", "归属未决不阻止通过", 'check(not undecided, "系统代理', 'check(True, "系统代理', PROXIED),
    ("X02", "代理进程本身就算发起者", 'if role == "eproc" and pid and pid not in proxies and name not in PROXY_NAMES]', 'if pid]', PROXIED),
    ("X03", "代理把自己写成发起者也算数", 'and pid and pid not in proxies and name not in PROXY_NAMES]', 'and pid]', PROXIED),
    ("X04", "只有 UUID 的 eproc 也算数", 'acts_for = [pid for', 'acts_for = "eproc :," in meta or [pid for', PROXIED),
    ("X05", "不看代理代表的 App", 'r"\\b(e?proc) ([^:,()]*):', 'r"\\b(proc) ([^:,()]*):', PROXIED),
    ("X06", "只认 mDNSResponder 一个代理", 'PROXY_NAMES = {RESOLVER, "nsurlsessiond", "networkservicepr", "com.apple.WebKit"}', 'PROXY_NAMES = {RESOLVER}', PROXIED),
    ("X07", "只看出站方向明确的代理报文", 'if packet["proxied"] and leaves(packet)]', 'if packet["proxied"] and packet["direction"] == "out"]', PROXIED),
    ("X08", "组播例外不限目标", '\n            and any(same_endpoint(packet["target"], group) for group in MDNS_GROUPS))', ')', LISTED),
    ("X09", "组播例外不限来源端口", ' and packet["source"][1] == 5353\n', '\n', LISTED),
    ("X10", "组播例外不限进程", 'packet["proxy"] == RESOLVER and packet["protocol"]', 'packet["protocol"]', LISTED),
    ("X11", "App 退出后的代理报文不判定", 'if packet["time"] < since else', 'if not since <= packet["time"] <= since + 600 else', LISTED),
    ("X12", "App 启动前的报文也判定", 'min([p["start"] for p in ctx.processes], default=ctx.started)', '0', LISTED),
    ("X13", "结论不写明排除了什么", '结论不含=f"{aside} 条', '结论不含=f"0 条', LISTED),
    ("X14", "记录里不写查询名", '"queries": QUERY.findall(ends["detail"])', '"queries": []', LISTED),
    ("X15", "场景未通过时不留代理报文", 'result["steps"], result["proxied"] = ctx.steps, ctx.proxied', 'result["steps"], result["proxied"] = ctx.steps, ctx.proxied if result["status"] == "passed" else {"attributed": 0, "unattributed": []}', LISTED),

    ("X16", "没有名字的代理 PID 算作发起者", ' and pid not in proxies', '', PROXIED),
    ("X17", "PID 0 算作发起者", 'if role == "eproc" and pid and', 'if role == "eproc" and', PROXIED),
    ("X18", "组播例外不限 UDP", 'packet["proxy"] == RESOLVER and packet["protocol"] == "udp" and', 'packet["proxy"] == RESOLVER and', LISTED),
    ("X19", "组播例外的目标不看端口", 'same_endpoint(packet["target"], group)', 'same_endpoint((packet["target"][0], 5353), group)', LISTED),
    ("X20", "首次启动后两秒才开始判定", 'if packet["time"] < since else', 'if packet["time"] < since + 2 else', LISTED),
    ("X21", "与首次启动同时的报文不判定", 'if packet["time"] < since else', 'if packet["time"] <= since else', LISTED),

    # Controls and attribution.
    ("D01", "对照不看 curl 退出码", 'check(curl.returncode == 0, f"对照请求', 'check(True, f"对照请求', CONTROLS),
    ("D02", "回环对照接受空请求集", 'len(requests) == 1 and requests[0]["completed"]', 'all(r["completed"] for r in requests)', CONTROLS),
    ("D03", "回环对照不要求请求完成", 'len(requests) == 1 and requests[0]["completed"]', 'len(requests) == 1', CONTROLS),
    ("D04", "全局对照不要求归因回环请求", 'check(not unattributed_requests(packets, requests, [local["process"]])', 'check(True', CONTROLS),
    ("D05", "省去非回环对照", '        prove_outside(running, popen)\n', '', CONTROLS),
    ("D06", "非回环对照接受同进程的任意包", 'connected(packets, control):', 'connected(packets, control):\n    return any(sent_by(p, [control["process"]]) for p in packets)\n\n\ndef replaced(packets, control):', CONTROLS),
    ("D07", "非回环对照不核对进程", 'any(sent_by(packet, [control["process"]]) and packet["protocol"]', 'any(packet["protocol"]', CONTROLS),
    ("D08", "非回环对照不要求新连接", 'packet["protocol"] == "tcp" and packet["opens"]\n', 'packet["protocol"] == "tcp"\n', CONTROLS),
    ("D09", "非回环对照不核对本地一端", ' and same_endpoint(packet["source"], control["local"])', '', CONTROLS),
    ("D21", "非回环对照只核对本地端口、不核对本地 IP", 'same_endpoint(packet["source"], control["local"])', 'packet["source"][1] == control["local"][1]', CONTROLS),
    ("D22", "非回环对照接受 UDP", 'packet["protocol"] == "tcp" and packet["opens"]\n', 'packet["opens"]\n', CONTROLS),
    ("D23", "回环归因不比较服务端口", 'same_endpoint(packet["target"], (request["server"], request["server_port"]))', 'same_endpoint((packet["target"][0], 0), (request["server"], 0))', PACKETS),
    ("D24", "同上，场景级", 'same_endpoint(packet["target"], (request["server"], request["server_port"]))', 'same_endpoint((packet["target"][0], 0), (request["server"], 0))', FAULTS),
    ("D25", "回环归因不比较服务端地址", 'same_endpoint(packet["target"], (request["server"], request["server_port"]))', 'packet["target"][1] == request["server_port"]', CONTROLS),
    ("D27", "回环归因接受 UDP，全局对照", 'sent_by(packet, processes) and packet["protocol"] == "tcp"\n', 'sent_by(packet, processes)\n', CONTROLS),
    ("D28", "同上，场景级", 'sent_by(packet, processes) and packet["protocol"] == "tcp"\n', 'sent_by(packet, processes)\n', FAULTS),
    ("D26", "服务端地址不取自实际连接", 'self.connection.getsockname()))', '("127.0.0.1", feed.port)))', "ObservationTests.test_feed_serves_its_variant_records_requests_and_becomes_unreachable"),
    ("D10", "最终抓包不要求仍有非回环对照", 'check(self.control is None or connected(packets, self.control)', 'check(True', CONTROLS),
    ("D11", "非回环对照可以连到本机", 'check(not is_loopback(control["remote"][0])', 'check(True', CONTROLS),
    ("D12", "归因不看方向", 'return packet["direction"] == "out" and any(', 'return any(', FAULTS),
    ("D13", "归因按进程名而不是 PID", '        pid == process["pid"] and process["start"]', '        _ in APP_PROCESS_NAMES and process["start"]', FAULTS),
    ("D14", "归因不看进程启动时间", 'process["start"] <= packet["time"] <=', 'packet["time"] <=', PACKETS),
    ("D15", "归因不看进程结束时间", ' <= (process["end"] or float("inf"))', '', PACKETS),
    ("D16", "归因不看客户端地址", 'same_endpoint(packet["source"], (request["client"], request["client_port"]))', 'packet["source"][1] == request["client_port"]', PACKETS),
    ("D17", "归因不看请求时间", 'abs(packet["time"] - request["time"]) <= ATTRIBUTION_SECONDS', 'True', PACKETS),
    ("D18", "场景不要求归因每个请求", 'check(not missed, f"抓包没有把', 'check(True, f"抓包没有把', FAULTS),
    ("D19", "不记录进程启动时间", '"start": self.host.started(pid)', '"start": 0', LIFETIME),
    ("D20", "不记录进程结束时间", '                process["end"] = self.clock.time()', '                pass', LIFETIME),

    # The capture is complete, or it is a failure.
    ("E01", "接受丢包", 'check(int(dropped[1]) == 0', 'check(True', CAPTURE),
    ("E02", "接受没有丢包统计", 'check(dropped, "抓包没有给出丢包统计，不能证明记录完整")\n        check(int(dropped[1]) == 0, f"抓包丢失了 {int(dropped[1])} 个包，不能证明记录完整")', 'pass', CAPTURE),
    ("E03", "接受抓包异常退出", 'check(self.process.returncode == 0, f"抓包没有正常结束', 'check(True, f"抓包没有正常结束', CAPTURE),
    ("E04", "接受抓包中途结束", 'check(self.process.poll() is None, "抓包在场景结束前', 'check(True, "抓包在场景结束前', CAPTURE),
    ("E05", "读取失败当作没有出站", 'check(result.returncode == 0, f"读取抓包失败', 'check(True, f"读取抓包失败', CAPTURE),
    ("E06", "跳过无法解读的 IP 记录", "check(not re.match(r\"\\d+\\.\\d+ .*\\bIP6? \", line)", "check(True", FLOWS),
    ("E07", "没有请求也给出零出站结论", 'check(requests, "本场景没有观察到', 'check(True, "本场景没有观察到', "ScenarioTests.test_a_scenario_without_any_request_has_no_control"),
    ("E08", "改回经 sudo 发送 SIGINT 结束抓包", '"kill", "-TERM"', '"kill", "-INT"', "CaptureTests.test_capture_stops_through_sudo_without_forced_kill"),

    # Zero requests and preferences.
    ("F01", "观察窗口之后的请求不再追查", 'check(actual == expected, f"{step}：观察之后', 'check(True, f"{step}：观察之后', FAULTS),
    ("F02", "慢启动耗尽观察窗口", '        observed = self.clock.time()\n        self.clock.sleep(OBSERVE_SECONDS)\n        appcast, archive = self.count(start)\n        check((appcast, archive) == (0, 0)',
     '        observed = self.clock.time()\n        self.clock.sleep(max(0, start + OBSERVE_SECONDS - observed))\n        appcast, archive = self.count(start)\n        check((appcast, archive) == (0, 0)', FAULTS),
    ("F03", "手动检查可以改开关", 'check(actual == preference, f"{step}：自动检查开关', 'check(True, f"{step}：自动检查开关', FAULTS),
    ("F04", "点击前不要求其他 App 在前台", 'check(ctx.bridge.call("frontmost") != process["pid"]', 'check(True', FAULTS),

    # Rejection, failure, and authorization stages.
    ("G01", "拒绝不要求 ZIP 完整下载", 'check(downloads(ctx.feed.since(start))', 'check(True', FAULTS),
    ("G02", "拒绝不要求对应的校验原因", 'ctx.sparkle_says(start, VALIDATION_FAILED, reason, process="Autoupdate")', 'ctx.sparkle_says(start, process="Autoupdate")', FAULTS),
    ("G03", "替换失败不核对 EPERM", 'check(any(NOT_PERMITTED.search(line) for line in said if SWAP_FAILED in line)', 'check(True', FAULTS),
    ("G04", "替换失败不要求到达最终阶段", 'ctx.sparkle_says(start, FINAL_STAGE_FAILED, SWAP_FAILED, f"{MOVE_FAILED} {ctx.host.installed}",\n                                process="Autoupdate")',
     '[f"{SWAP_FAILED} NSPOSIXErrorDomain Code=1"]', FAULTS),
    ("G05", "授权安装不核对归属", 'check(after["owner"] == "0:0"', 'check(True', FAULTS),

    # The extension.
    ("H01", "扩展只核对版本、不核对代码摘要", 'installed == expected and installed["version"]', 'installed["version"]', FAULTS),
    ("H02", "更换后不核对磁盘上的扩展", 'installed, seen = check_extension(ctx, step), []', 'installed, seen = ctx.host.extension_identity(), []', FAULTS),
    ("H03", "登记的扩展可以是旧版", 'return seen[-1] if is_new(seen[-1]) else None', 'return seen[-1]', FAULTS),
    ("H04", "刷新请求可以来自其他进程", 'return (asked, handled) if asked and handled else None', 'return (asked, handled) if handled else None', FAULTS),
    ("H05", "日志可以早于起点", '        if logged >= start:', '        if True:', "EvidenceTests.test_log_entries_before_the_start_are_dropped"),
    ("H06", "首次重启前的登记版本不等待", 'while not is_new(registration) and', 'while False and', OBSERVED),
    ("H07", "首次重启前的登记版本成为判据", 'check(registration, "退出安装后', 'check(is_new(registration), "退出安装后', OBSERVED),
    ("H08", "缺截图仍通过", 'if result["status"] == "passed" and (status != 0 or lost):', 'if False:', "EvidenceTests.test_a_missing_screenshot_fails_a_passed_scenario"),

    # Data compatibility.
    ("S01", "不比较恢复的合成记录", 'check(again == written', 'check(True', SCHEMA),
    ("S02", "不核对错误码", 'refused.returncode != 0 and code == "schema_ahead"', 'refused.returncode != 0', SCHEMA),
    ("S03", "不写明取证范围", 'ctx.record("取证范围"', 'ctx.record("其他"', SCHEMA),

    # Authorization rules come back.
    ("P01", "先改写、后保存原定义", '        self.save({right: self.read(right) for right in self.rights})\n', '', RIGHTS + "test_a_killed_run_leaves_a_record_the_cleanup_restores"),
    ("P02", "恢复后不读回", 'check(same, f"{right} 没有恢复为', 'check(True, f"{right} 没有恢复为', RIGHTS + "test_incomplete_restore_is_a_failure"),
    ("P03", "恢复期间不挡信号", 'with shielded() as received:', 'with contextlib.nullcontext([]) as received:', RIGHTS + "test_a_signal_between_the_writes_or_during_the_restore_still_restores"),
    ("P04", "读取出错当作不存在", 'check(b"-60005" in result.stdout + result.stderr', 'check(True', RIGHTS + "test_other_read_errors_are_not_absence"),
    ("P05", "入口不接管终止信号", '        with interruptible():\n            return options.action(options)', '        return options.action(options)', RIGHTS + "test_every_command_unwinds_on_a_termination_signal"),

    # The handoff.
    ("A01", "宿主与子进程同时消失也算排空", 'elif self.children and self.drained is None and self.probes.alive(self.pid):', 'elif self.children and self.drained is None:', ORDER),
    ("A02", "不要求观察到排空", 'check(self.drained is not None', 'check(True', ORDER),
    ("A03", "宿主退出后即放行 CLI 例外", 'call["end"] >= handoff.intact and', 'call["end"] >= handoff.exited and', CALLS),
    ("A04", "更换后仍放行 CLI 例外", ' and call["begin"] <= handoff.replaced\n', '\n', CALLS),
    ("A05", "接受 H4 之外的结果", 'check(call["outcome"], f"CLI', 'check(True, f"CLI', CALLS),
    ("A06", "不要求窗口内有调用", 'check(any(c["end"] >= handoff.exited and c["begin"] <= handoff.replaced for c in calls)', 'check(True', CALLS),
    ("A07", "未完成部分不阻止 A7", '    if A7_UNFINISHED:', '    if False:', "ScenarioTests.test_a7_is_not_executed_while_its_own_part_is_unfinished"),
    ("A08", "不要求看到退出与更换之间", 'check(self.between', 'check(True', ORDER),
    ("A09", "不核对残留子进程", 'check(not left', 'check(True', ORDER),
    ("A10", "允许两个宿主", 'check(self.together <= 1 and not self.held_together', 'check(True', ORDER),
    ("A11", "交接后不登记新宿主", '    ctx.wait_relaunched(process["pid"], expected=(handoff.fresh, handoff.fresh_started))',
     '', "HandoffTests.test_the_scenario_observes_from_before_the_restart"),
    ("A12", "交接后只看 PID 不看启动时刻", '(pid, process["start"]) == expected', 'pid == expected[0]',
     "HandoffTests.test_a7_never_adopts_a_different_process_or_its_request"),
    ("A13", "交接后接纳同路径的其他宿主", '(pid, process["start"]) == expected', 'True',
     "HandoffTests.test_a7_never_adopts_a_different_process_or_its_request"),
]


def run(source, tests):
    """Runs the named tests against one version of the module."""
    with tempfile.TemporaryDirectory() as root:
        scripts = Path(root) / "scripts"
        scripts.mkdir()
        for name in COPIED:
            (scripts / name).write_bytes((SCRIPTS / name).read_bytes())
        (scripts / MODULE).write_text(source, encoding="utf-8")
        result = subprocess.run([sys.executable, "-B", scripts / TESTS, *tests], capture_output=True, text=True, timeout=300)
    return result.returncode, result.stderr


def judge(source, mutation):
    """None when the named test caught the change, else what went wrong."""
    _, _, old, new, test = mutation
    if source.count(old) != 1:
        return f"原文出现 {source.count(old)} 次，条目已过期"
    try:
        compile(changed := source.replace(old, new), MODULE, "exec")
    except SyntaxError as error:
        return f"改动后无法编译：{error}"
    status, output = run(changed, [test])
    if status == 0:
        return "没有被发现"
    lines = output.splitlines()
    if any(line.startswith("ERROR:") for line in lines) or not any(line.startswith("FAIL:") for line in lines):
        return "测试出错而不是判定未通过：" + (lines[-1] if lines else "")
    return None


def main(selected):
    source = (SCRIPTS / MODULE).read_text(encoding="utf-8")
    known = [mutation[0] for mutation in MUTATIONS]
    if len(set(known)) != len(known) or set(selected) - set(known):
        print(f"重复或未知的编号：{sorted(set(selected) - set(known))}", file=sys.stderr)
        return 2
    chosen = [mutation for mutation in MUTATIONS if not selected or mutation[0] in selected]
    status, output = run(source, sorted({mutation[4] for mutation in chosen}))
    if status != 0:
        print(f"对照不成立，未改动的模块没有通过：\n{output}", file=sys.stderr)
        return 1
    with ThreadPoolExecutor(4) as pool:
        problems = list(pool.map(lambda mutation: judge(source, mutation), chosen))
    for (identifier, title, _, _, test), problem in zip(chosen, problems):
        print(f"{identifier} {'漏过' if problem else '发现'} {title} → {problem or test}")
    missed = sum(problem is not None for problem in problems)
    print(f"{len(chosen)} 项反向变异，{len(chosen) - missed} 项被指定的测试发现，{missed} 项漏过；未改动的模块全部通过")
    return 1 if missed else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))

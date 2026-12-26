#!/usr/bin/env python3
"""Proves that the tests of the acceptance's judgement notice when it is weakened.

Each entry changes one criterion in a temporary copy of the acceptance
or diagnostic source and names the test that must then fail. An entry
counts only when that test reports FAIL: a crash or a test that still passes is
a gap. The unchanged copy must pass every named test first.

Usage: test-sparkle-update-acceptance-mutations.py [ID ...]
"""
import subprocess
import sys
import tempfile
from textwrap import indent
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

SCRIPTS = Path(__file__).resolve().parent
MODULE, TESTS = "sparkle_update_acceptance.py", "test-sparkle-update-acceptance.py"
PROBES = "sparkle_rehearsal_probes.py"
LOG = "sparkle_acceptance_log.py"
AUTH_SOURCE = "sparkle-rehearsal-authorization.m"
ACCEPTANCE_ENTRY = "test-sparkle-update-acceptance.sh"
COPIED = (MODULE, TESTS, PROBES, LOG, AUTH_SOURCE, ACCEPTANCE_ENTRY, "sparkle-update-acceptance-record.md",
          "testdata/sparkle-widget-rehearsal-51561150587.ndjson", "testdata/sparkle-widget-real-success.ndjson",
          "testdata/sparkle-widget-rehearsal-51583355661.ndjson", "testdata/sparkle-privacy-run-51607051602.json")

FAULTS = "ScenarioTests.test_each_misbehaviour_fails_its_scenario"
FLOWS = "ObservationTests.test_lines_and_flows_that_cannot_be_attributed_are_failures"
PACKETS = "ObservationTests.test_packets_are_attributed_by_process_and_effective_process"
PROXIED = "ScenarioTests.test_a_proxied_lookup_belongs_to_its_effective_process"
LISTED = "ScenarioTests.test_proxied_traffic_without_an_originator_is_listed_whatever_the_result"
CONTROLS = "ControlTests.test_both_controls_are_needed"
CAPTURE = "CaptureTests.test_an_incomplete_or_unreadable_capture_is_never_empty"
LIFETIME = "ScenarioTests.test_each_run_of_the_app_is_a_pid_with_its_own_lifetime"
PROXY_BACKGROUND = "ScenarioTests.test_privacy_system_proxy_exception_requires_verified_path_and_apple_destination"
LOCAL_RDNS = "ScenarioTests.test_privacy_local_reverse_dns_needs_verified_resolver_and_all_local_ptr_questions"
ORDER = "HandoffTests.test_anything_not_witnessed_or_out_of_order_fails"
CALLS = "HandoffTests.test_cli_results_are_judged_against_the_window"
SCHEMA = "SchemaTests.test_only_a_restored_record_and_the_error_field_pass"
RIGHTS = "AuthorizationTests."
REHEARSAL = "RehearsalProbeTests."
AUTH_RESULT = REHEARSAL + "test_authorization_reports_root_denial_and_unfinished_and_removes_owned_job"
AUTH_STATIC = REHEARSAL + "test_native_authorization_source_submits_only_the_bounded_id_fixture"
WIDGET_DIAGNOSTIC = REHEARSAL + "test_widget_uses_only_the_reload_argument_and_keeps_raw_logs_and_cleanup"
WIDGET_RUN = REHEARSAL + "test_rehearsal_51561150587_registration_logs_do_not_prove_client_handling"
WIDGET_SUCCESS = REHEARSAL + "test_formal_install_external_request_proves_processing_despite_ignoring_note"
WIDGET_ARRIVAL = REHEARSAL + "test_kind_specific_reload_date_is_manual_review_but_all_is_registration_noise"
OTHER_FILES = {**dict.fromkeys(("Q01", "Q02", "Q03", "Q04", "Q05", "Q09", "Q10", "Q11", "Q12", "Q13", "Q15", "Q17",
                              "Q18", "Q19", "Q20", "Q21", "Q22", "X71"), PROBES),
               **dict.fromkeys(("Q06", "Q07", "Q08"), AUTH_SOURCE),
               **dict.fromkeys(("H05", "H20", "H21", "H22", "H23", "H25"), LOG), "X66": ACCEPTANCE_ENTRY}

REQUIRED_MARKER = "ScenarioTests.test_required_log_boundary_failure_fails_acceptance_scenario"


def allow_without_marker(variable, padding):
    return indent(
        f"try:\n    {variable} = ctx.host.log_boundary()\n"
        f"except Exception:\n    from types import SimpleNamespace\n"
        f"    {variable} = SimpleNamespace(wall_time=0, query_start=0, includes=lambda entry: True)\n",
        padding,
    )


# (id, what is weakened, text, replacement, test that must fail)
MUTATIONS = [
    ("U01", "安装器只看进程名", 'and Path(p["path"]).resolve() in paths', 'and True',
     "ObservationTests.test_unrelated_sparkle_processes_are_neither_evidence_nor_cleanup_targets"),
    ("U02", "按同名进程归属网络流量", '"AgentDeckWidget"}', '"AgentDeckWidget", "Updater", "Autoupdate"}',
     "ObservationTests.test_unrelated_sparkle_processes_are_neither_evidence_nor_cleanup_targets"),
    ("U03", "后台连接失败不核对进程", 'if e["pid"] == pid and url in e["message"]', 'if url in e["message"]', FAULTS),
    ("U04", "后台连接失败不核对端点", 'and url in e["message"]', '', FAULTS),
    ("U05", "手动复用后台失败", 'ctx.connection_failure(manual_start,', 'ctx.connection_failure(background_start,', FAULTS),
    ("U06", "授权延迟只看请求数", 'return downloads(ctx.feed.since(start))', 'return ctx.count(start)[1]', FAULTS),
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
    ("X05", "不看代理代表的 App", r'r"\b(e?proc) ([^:,()]*):(\d+)"', r'r"\b(proc) ([^:,()]*):(\d+)"', PROXIED),
    ("X06", "只认 mDNSResponder 一个代理", 'PROXY_BASENAMES = {basename[:width]: basename for basename in PROXY_EXECUTABLES for width in (15, 16, len(basename))}',
     'PROXY_BASENAMES = {RESOLVER: RESOLVER}', PROXIED),
    ("X07", "只看出站方向明确的代理报文",
     'if not packet["proxied"] or not leaves(packet):\n            continue\n        path, verdict',
     'if not packet["proxied"] or packet["direction"] != "out":\n            continue\n        path, verdict', PROXIED),
    ("X13", "结论不写明排除了什么", '结论不含=f"{aside} 条', '结论不含=f"0 条', LISTED),
    ("X14", "记录里不写查询名", '"queries": [name for _, name in questions]', '"queries": []', LISTED),
    ("X15", "场景未通过时不留代理报文", 'result["steps"], result["proxied"] = ctx.steps, ctx.proxied',
     'result["steps"], result["proxied"] = ctx.steps, ctx.proxied if result["status"] == "passed" else []',
     LISTED),
    ("X25", "代理的 eproc 指向 App 仍忽略其出站", 'outside = outside_targets(packets, ctx.pids)',
     'outside = outside_targets([p for p in packets if not p["proxied"]], ctx.pids)', PROXIED),
    ("X32", "不核实系统可执行路径", 'elif not path:', 'elif False:',
     "ScenarioTests.test_own_system_traffic_requires_control_system_path_and_no_eproc"),
    ("X33", "没有有效归属对照也放行", 'elif not attribution_proven:', 'elif False:',
     "ScenarioTests.test_own_system_traffic_requires_control_system_path_and_no_eproc"),
    ("X34", "无法识别的 eproc 当成没有 eproc", 'elif packet["effective_count"] != len(packet["effective_owners"]):', 'elif False:', PROXIED),
    ("X35", "归属对照允许其它 PID", 'and packet["effective_owners"][0][1] == control["pid"]', '',
     "RunTests.test_shared_resolver_control_checks_its_packet_and_helper"),
    ("X36", "只有 privacy 取得代理路径证据", 'system_proxies = ctx.finish_proxy_paths(sampler)',
     'system_proxies = ctx.finish_proxy_paths(sampler) if name == "privacy" else {}', PROXIED),
    ("X37", "忽略进程观察的开始时刻", 'record["first_seen"] <= packet["time"] <= record["last_seen"]',
     'packet["time"] <= record["last_seen"]', "ScenarioTests.test_system_proxy_path_needs_matching_name_and_bracketed_lifetime"),
    ("X38", "忽略进程观察的结束时刻", 'record["first_seen"] <= packet["time"] <= record["last_seen"]',
     'record["first_seen"] <= packet["time"]', "ScenarioTests.test_system_proxy_path_needs_matching_name_and_bracketed_lifetime"),
    ("X39", "不核对抓包进程名与路径名", 'and record["path"] in allowed', '',
     "ScenarioTests.test_system_proxy_path_needs_matching_name_and_bracketed_lifetime"),
    ("X40", "代理证据不保留原始行", 'row = {"raw": safe_proxy_text(packet["raw_line"], private), "pid":', 'row = {"raw": "", "pid":',
     "ScenarioTests.test_proxy_evidence_preserves_header_masks_local_data_and_aligns_table"),
    ("X41", "摘要省掉 PID 与路径表头", '"条数", "PID", "路径", "eproc", "依据"', '"条数", "eproc", "依据"',
     "ScenarioTests.test_proxy_evidence_preserves_header_masks_local_data_and_aligns_table"),
    ("X42", "真实验收吞掉归属对照失败", '                prove_proxy_attribution(work, host)',
     '                with contextlib.suppress(Failure):\n                    prove_proxy_attribution(work, host)',
     "RunTests.test_missing_proxy_attribution_blocks_acceptance_before_scenarios"),
    ("X43", "演练跳过归属对照", '("系统代理归属对照与无 App 静置", proxy_controls)',
     '("系统代理归属对照与无 App 静置", lambda: None)',
     "RehearsalProbeTests.test_probe_verdicts_do_not_change_existing_rehearsal_exit_status"),
    ("X11", "App 启动前的未决代理报文不检查",
     'if packet["time"] < since:\n        basis += "（App 首次启动前）"',
     'if packet["time"] < since:\n        verdict = "App 启动前，不判定"\n        basis += "（App 首次启动前）"', LISTED),
    ("X44", "静态检查漏掉 Swift 后台会话", r'\bbackground\s*\(\s*withIdentifier\s*:', r'\bno_background\s*\(',
     "EvidenceTests.test_static_guard_checks_prod_background_sessions_not_foreground_or_tests"),

    ("X45", "省略抓包结束前读取尾部报文的等待", '            self.pause(2)\n', '',
     "CaptureTests.test_capture_drains_tail_batch_before_stopping"),
    ("X46", "把代理自己的 eproc 当成另一发起者",
     'elif any(pid != packet["proxy_pid"] for _, pid in packet["effective_owners"]):', 'elif packet["effective_owners"]:',
     "ScenarioTests.test_proxy_self_eproc_remains_system_traffic_and_requires_review"),
    ("X47", "归属对照不核对系统路径", 'and system_proxy_path(packet, history) is not None)', ')',
     "RunTests.test_shared_resolver_control_checks_its_packet_and_helper"),
    ("X48", "前台助手失败仍采用抓包", 'check(client.returncode == 0, f"前台 DNS 对照助手失败：{stderr.strip()}")', 'pass',
     "RunTests.test_shared_resolver_control_checks_its_packet_and_helper"),
    ("X49", "演练放行静置期间的归属未决",
     'not any(row["verdict"] in ("归属未决", "App 出站") for row in outcome["proxied"]),\n              "演练静置',
     'True,\n              "演练静置', "RunTests.test_idle_rehearsal_stops_at_classified_daemon_and_saves_all_verdicts"),
    ("X50", "归属对照不核对发起进程活动时间", '            and control["start"] <= packet["time"] <= control["end"]\n', '',
     "RunTests.test_shared_resolver_control_checks_its_packet_and_helper"),
    ("X51", "归属对照接受其他查询名",
     '\n            and control["name"] in [name.rstrip(",").rstrip(".").lower() for name in packet["queries"]])', ')',
     "RunTests.test_shared_resolver_control_checks_its_packet_and_helper"),
    ("X52", "归属对照接受非 DNS 目标端口", ' and packet["target"][1] == 53\n', '\n',
     "RunTests.test_shared_resolver_control_checks_its_packet_and_helper"),
    ("X53", "已有 App 时仍做归属对照", 'check(not host.app_processes(), "归属对照要求没有已启动的 App")', 'pass',
     "RunTests.test_shared_resolver_control_checks_its_packet_and_helper"),
    ("X54", "采样线程未停止时仍保留历史", '        if sampler.is_alive():\n            return {}\n', '',
     "RunTests.test_proxy_history_needs_stopped_sampler_and_final_sample"),
    ("X55", "省略抓包停止后的路径采样", '            return {}\n        self.sample_proxy_paths()\n', '            return {}\n',
     "RunTests.test_proxy_history_needs_stopped_sampler_and_final_sample"),
    ("X56", "场景丢弃比抓包更早启动的采样器",
     'sampler = sampler or ctx.start_process_sampler(capture_proxies=ctx.capture is not None)',
     'sampler = ctx.start_process_sampler(capture_proxies=ctx.capture is not None)',
     "RunTests.test_scenario_keeps_the_sampler_started_before_capture"),
    ("X57", "任意代理流量都可提前结束演练静置",
     'if packet["proxy_sender"] != BACKGROUND_SESSION_PROXY or not leaves(packet):', 'if not packet["proxied"] or not leaves(packet):',
     "RunTests.test_idle_rehearsal_stops_at_classified_daemon_and_saves_all_verdicts"),
    ("X58", "没有观察到 nsurlsessiond 即判失败",
     'outcome["observation"] = "已观察到" if observed else "未观察到"',
     'outcome["observation"] = "已观察到" if observed else "未观察到"\n        check(observed, "静置没有观察到")',
     "RunTests.test_idle_rehearsal_stops_at_classified_daemon_and_saves_all_verdicts"),
    ("X59", "场景摘要不列出人工判读计数", ', 其中须人工判读=f"{manual} 条"', '',
     "ScenarioTests.test_proxy_self_eproc_remains_system_traffic_and_requires_review"),

    ("X60", "登记观察错误仍允许首次启动",
     '        if require_installed_path:\n            raise Failure(f"{step}：未取得可核实的 Widget 登记查询：{error}") from error',
     '        pass', "ScenarioTests.test_flow_requires_successfully_recorded_prelaunch_query"),
    ("X61", "把非零退出但 stdout 为空登记的查询当成功",
     'check(result.returncode == 0, f"读取 Widget 扩展登记失败', 'check(True, f"读取 Widget 扩展登记失败',
     "ScenarioTests.test_flow_requires_successfully_recorded_prelaunch_query"),
    ("X62", "原文写入失败仍接受登记查询",
     'check(not errors, f"无法保存 Widget 登记查询证据', 'check(True, f"无法保存 Widget 登记查询证据',
     "ScenarioTests.test_flow_requires_successfully_recorded_prelaunch_query"),
    ("X63", "一个已归属的 DNS 查询即可证明对照",
     'demonstrated = bool(queries) and attributed == len(queries)', 'demonstrated = attributed > 0',
     "RunTests.test_shared_resolver_control_checks_its_packet_and_helper"),
    ("X64", "以 16 字符前缀认证同族 WebKit 进程",
     'and record["path"] in allowed]', 'and Path(record["path"]).name[:16] == packet["proxy_sender"]]',
     "ScenarioTests.test_rehearsal_system_proxy_executables_match_full_basename_and_location"),
    ("X65", "系统进程采样接受任意位置的同名文件",
     'if resolved in PROXY_EXECUTABLES[path.name]:', 'if True:',
     "ScenarioTests.test_rehearsal_system_proxy_executables_match_full_basename_and_location"),
    ("X66", "build 和 rehearse 跳过候选源码前置检查",
     'python3 -B "$helper" check-foreground-sessions', ':',
     "EvidenceTests.test_build_and_rehearse_reject_background_sessions_before_preparing"),
    ("X67", "混合归属对照先漏掉没有 eproc 的查询",
     'queries = [packet for packet in packets if resolver_control_query(packet, control)]',
     'queries = [packet for packet in packets if packet["effective_count"] and resolver_control_query(packet, control)]',
     "RunTests.test_shared_resolver_control_checks_its_packet_and_helper"),

    ("X68", "先过滤缺解析器发送者的 nonce 查询",
     'return (packet["direction"] != "in" and packet["target"][1] == 53',
     'return (packet["proxy_sender"] == RESOLVER and packet["direction"] != "in" and packet["target"][1] == 53',
     "RunTests.test_shared_resolver_control_checks_its_packet_and_helper"),
    ("X69", "先过滤缺方向的 nonce 查询", 'return (packet["direction"] != "in" and packet["target"][1] == 53',
     'return (packet["direction"] == "out" and packet["target"][1] == 53',
     "RunTests.test_shared_resolver_control_checks_its_packet_and_helper"),
    ("X70", "不保存归属未决的 nonce 报文", '            output.write(json.dumps(row, ensure_ascii=False) + "\\n")\n    return attributed',
     '            if matches:\n                output.write(json.dumps(row, ensure_ascii=False) + "\\n")\n    return attributed',
     "RunTests.test_shared_resolver_control_checks_its_packet_and_helper"),
    ("X71", "允许混合登记中存在缺 Path 的 Widget",
     'needs_path = entry[1] == "com.kitdine.agentdeck.widget"', 'needs_path = False',
     "ScenarioTests.test_flow_rejects_a_pathless_widget_block_without_requiring_unique_prelaunch_registration"),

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
    ("G02", "拒绝不要求对应的校验原因", 'ctx.sparkle_says(boundary, VALIDATION_FAILED, reason, process="Autoupdate")', 'ctx.sparkle_says(boundary, process="Autoupdate")', FAULTS),
    ("G03", "替换失败不核对 EPERM", 'check(any(NOT_PERMITTED.search(line) for line in said if SWAP_FAILED in line)', 'check(True', FAULTS),
    ("G04", "替换失败不要求到达最终阶段", 'ctx.sparkle_says(boundary, FINAL_STAGE_FAILED, SWAP_FAILED, f"{MOVE_FAILED} {ctx.host.installed}",\n                                process="Autoupdate")',
     '[f"{SWAP_FAILED} NSPOSIXErrorDomain Code=1"]', FAULTS),
    ("G05", "授权安装不核对归属", 'check(after["owner"] == "0:0"', 'check(True', FAULTS),

    # The extension.
    ("H01", "扩展只核对版本、不核对代码摘要", 'installed == expected and installed["version"]', 'installed["version"]', FAULTS),
    ("H02", "更换后不核对磁盘上的扩展", 'installed = check_extension(ctx, step)', 'installed = ctx.host.extension_identity()', FAULTS),
    ("H03", "登记的扩展可以是旧版", 'return registration if is_new(registration) else None', 'return registration', FAULTS),
    ("H05", "把同次操作前的旧记录算进来", 'entry["machTimestamp"] > self.ticks', 'entry["machTimestamp"] > 0',
     "EvidenceTests.test_log_entries_before_the_start_are_dropped_despite_wall_clock_order"),
    ("H20", "用墙钟过滤本次日志", 'entry["machTimestamp"] > self.ticks',
     'datetime.strptime(entry["timestamp"], "%Y-%m-%d %H:%M:%S.%f%z").timestamp() >= self.wall_time',
     "EvidenceTests.test_rehearsal_clock_skew_fixture_keeps_all_current_widget_records"),
    ("H21", "计入其他启动会话的日志", 'entry.get("bootUUID") == self.boot and ', '',
     "EvidenceTests.test_log_entries_before_the_start_are_dropped_despite_wall_clock_order"),
    ("H22", "接受同类旧日志标记", 'entry["eventMessage"] == token and ', '',
     "EvidenceTests.test_log_boundary_waits_for_its_own_unified_log_marker"),
    ("H23", "查询统一日志时没有秒级余量", 'return self.wall_time - QUERY_MARGIN', 'return self.wall_time',
     "EvidenceTests.test_log_boundary_waits_for_its_own_unified_log_marker"),
    ("H24", "诊断日志标记失败则退出真实 flow",
     '    try:\n        return host.log_boundary()\n    except Exception as error:\n        return error',
     '    return host.log_boundary()',
     "ScenarioTests.test_missing_widget_log_boundary_is_only_a_flow_diagnostic"),
    ("H25", "标记始终未出现也放行",
     'raise LogBoundaryError("the acceptance boundary marker did not appear in the unified log")',
     'from types import SimpleNamespace\n        return SimpleNamespace(wall_time=0, query_start=0, includes=lambda entry: True)',
     "EvidenceTests.test_log_boundary_fails_if_marker_never_appears"),
    ("H26", "后台断网检查吞掉缺标记",
     '        background_start = ctx.host.log_boundary()\n', allow_without_marker("background_start", "        "), REQUIRED_MARKER),
    ("H27", "手动断网检查吞掉缺标记",
     '        manual_start = ctx.host.log_boundary()\n', allow_without_marker("manual_start", "        "), REQUIRED_MARKER),
    ("H28", "拒绝反例场景吞掉缺标记",
     '        boundary = ctx.host.log_boundary()\n        start, _ = ctx.launch()',
     allow_without_marker("boundary", "        ") + '        start, _ = ctx.launch()', REQUIRED_MARKER),
    ("H29", "安装失败场景吞掉缺标记",
     '    boundary = ctx.host.log_boundary()\n    _, process = ctx.launch()',
     allow_without_marker("boundary", "    ") + '    _, process = ctx.launch()', REQUIRED_MARKER),
    ("H30", "授权场景吞掉缺标记",
     '            boundary = ctx.host.log_boundary()\n            _, process = ctx.launch()',
     allow_without_marker("boundary", "            ") + '            _, process = ctx.launch()', REQUIRED_MARKER),
    ("H06", "退出安装后仍要求启动前有登记",
     '    check_extension(ctx, "退出安装后、首次重启前")',
     '    check(registration != "无登记", "启动前扩展没有登记")\n    check_extension(ctx, "退出安装后、首次重启前")',
     "ScenarioTests.test_flow_without_prelaunch_registration_preserves_all_three_raw_queries"),
    ("H07", "启动前接受其它登记路径", 'check(not other, f"{step}：Widget 已登记到其它路径：{other}")', 'pass',
     "ScenarioTests.test_flow_rejects_foreign_registration_before_first_launch"),
    ("H09", "登记查询暂时失败时立即退出",
     'except Failure as error:\n            last = str(error)\n            return None', 'except Failure as error:\n            raise',
     "ScenarioTests.test_flow_waits_through_temporary_post_restart_registration_errors"),
    ("H10", "登记超时后丢弃最后一次查询的错误", 'last = str(error)', 'last = None',
     "ScenarioTests.test_flow_reports_persistent_post_restart_registration_errors_after_the_wait"),
    ("H12", "把刷新诊断重新作为通过条件",
     '    ctx.record(label, **detail)', '    check(detail["分类"] == "positive", "missing Widget reload")\n    ctx.record(label, **detail)',
     "ScenarioTests.test_flow_keeps_widget_refresh_diagnostic_for_all_results_and_errors"),
    ("H13", "刷新采集或分类出错时退出场景",
     '    except Exception as error:\n        detail.update(分类="not_completed",', '    except Exception as error:\n        raise\n        detail.update(分类="not_completed",',
     "ScenarioTests.test_flow_keeps_widget_refresh_diagnostic_for_all_results_and_errors"),
    ("H14", "诊断产物省略不参与判定标记",
     'WIDGET_DIAGNOSTIC = "Widget 刷新日志（诊断，不参与判定）"', 'WIDGET_DIAGNOSTIC = "Widget 刷新日志"',
     "ScenarioTests.test_flow_keeps_widget_refresh_diagnostic_for_all_results_and_errors"),
    ("H15", "新版启动后不检查扩展登记",
     'registration = wait_widget_registration(ctx, f"{step}：系统登记的扩展不是新版", artifact)', 'registration = {"version": NEW_VERSION}',
     "ScenarioTests.test_flow_widget_registration_is_required_after_both_restarts"),
    ("H16", "不保存首次启动前登记查询原文",
     'snapshot = ctx.host.widget_registration_text(artifact)', 'snapshot = ctx.host.widget_registration_text()',
     "ScenarioTests.test_flow_without_prelaunch_registration_preserves_all_three_raw_queries"),
    ("H17", "诊断不保留统一日志原文",
     'raw_path.write_text(raw, encoding="utf-8")', 'pass',
     "ScenarioTests.test_flow_keeps_widget_refresh_diagnostic_for_all_results_and_errors"),
    ("H18", "新版完成登记后无需保持运行",
     '    check(any(process["pid"] == pid for process in ctx.host.app_processes()),\n          f"{step}：新版 App {pid} 没有保持运行")',
     '    pass',
     "ScenarioTests.test_flow_fails_when_restarted_app_exits_after_registration"),
    ("H19", "末次查询超时覆盖已有诊断分类",
     '        detail["末次查询错误"] = f"{type(error).__name__}: {error}"',
     '        detail.update(分类="not_completed", 末次查询错误=f"{type(error).__name__}: {error}")',
     "ScenarioTests.test_flow_retains_widget_diagnostic_after_last_query_times_out"),
    ("H08", "缺截图仍通过", 'if result["status"] == "passed" and (status != 0 or lost):', 'if False:', "EvidenceTests.test_a_missing_screenshot_fails_a_passed_scenario"),

    # Data compatibility.
    ("S01", "不比较恢复的合成记录", 'check(again == written', 'check(True', SCHEMA),
    ("S02", "不核对错误码", 'refused.returncode != 0 and code == "schema_ahead"', 'refused.returncode != 0', SCHEMA),
    ("S03", "不写明取证范围", 'ctx.record("取证范围"', 'ctx.record("其他"', SCHEMA),

    # Authorization rules come back.
    ("P01", "先改写、后保存原定义", '        self.save({right: self.read(right) for right in self.rights})\n', '', RIGHTS + "test_a_killed_run_leaves_a_record_the_cleanup_restores"),
    ("P02", "恢复后不读回", 'check(same, f"{right} 没有恢复为', 'check(True, f"{right} 没有恢复为', RIGHTS + "test_incomplete_restore_is_a_failure"),
    ("P03", "恢复期间不挡信号", 'with shielded() as received:\n            for right, saved',
     'with contextlib.nullcontext([]) as received:\n            for right, saved',
     RIGHTS + "test_a_signal_between_the_writes_or_during_the_restore_still_restores"),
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
    ("R01", "自动检查关闭时仍查找「稍后」按钮", 'self.bridge.call("close", window=ALERT_WINDOW)', 'self.bridge.call("click", button=LATER_BUTTON)',
     "ScenarioTests.test_correct_behaviour_passes"),
    ("R02", "标准流程关闭自动检查却要求「稍后」", 'def flow(ctx):\n    before = ctx.begin(checks=True)',
     'def flow(ctx):\n    before = ctx.begin(checks=False)', "ScenarioTests.test_correct_behaviour_passes"),
    ("R03", "HTTP 服务绑定时又走反向 DNS", 'TCPServer.server_bind(self)', 'super().server_bind()',
     "ObservationTests.test_both_http_services_bind_only_loopback_without_reverse_dns"),
    ("R04", "启动后盲目信任同路径进程", 'len(running) == 1 and running[0]["pid"] == pid', 'len(running) == 1',
     "ScenarioTests.test_an_unowned_or_reused_pid_never_receives_a_quit_or_signal"),
    ("R05", "清理时不比较 PID 启动时间", 'active and active["start"] == self.host.started(pid)', 'active',
     "ScenarioTests.test_an_unowned_or_reused_pid_never_receives_a_quit_or_signal"),
    ("R06", "任何同路径 root 安装器都算系统域任务", 'p["pid"] == job_pid and p["uid"] == 0', 'p["uid"] == 0', FAULTS),
    ("R07", "后台故障不检查界面", 'ctx.bridge.call("absent", text=ERROR_TEXT, window=ALERT_WINDOW, duration=20)',
     'ctx.clock.sleep(20)', FAULTS),
    ("R08", "任务已提交但没有 PID 仍当作没有任务", 'check(ctx.host.system_job() is None, "不允许交互时提交了系统域安装")',
     'check(not ctx.host.system_job(), "不允许交互时提交了系统域安装")', FAULTS),
    # Cold review R1: R09–R19 correspond to its X1–X11.
    ("R09", "退出后只等二十秒，不查授权弹框与系统任务", '    quiet_for(20)\n', '    ctx.clock.sleep(20)\n', FAULTS),
    ("R10", "下载后只等待，不查授权弹框与系统任务", '    quiet_for(STAGE_SECONDS)\n', '    ctx.clock.sleep(STAGE_SECONDS)\n', FAULTS),
    ("R11", "重启后不校验进程启动来源",
     'check(self.relaunch_requested and self.relaunch_requested[0] == old_pid\n                  and self.host.started(process["pid"]) >= self.relaunch_requested[1],',
     'check(True,', FAULTS),
    ("R12", "接受无法读取的 root 归属包内资源", 'not access["inaccessible_count"] and ', '', FAULTS),
    ("R13", "稍后提醒后再查不核对请求次数", 'check(ctx.count(checked_again) == (1, 0),', 'check(True,', FAULTS),
    ("R14", "授权延迟时允许重启按钮出现", '    ctx.bridge.call("absent", button=RELAUNCH_BUTTON)\n', '', FAULTS),
    ("R15", "清理失败不改变场景结论",
     'result.update(status="failed", reason=f"{reason}；清理：{error}" if reason else f"清理：{error}")',
     'pass', "EvidenceTests.test_cleanup_failure_fails_the_scenario_and_preserves_prior_diagnostics"),
    ("R16", "不采样已退出 App 的安装器", ' | {p["pid"] for p in self.host.updaters()}', '',
     "ObservationTests.test_sampling_keeps_installers_and_unregistered_app_descendants_in_the_network_verdict"),
    ("R17", "丢弃进程采样结果", 'self.pids |= self.host.tree(roots)', 'self.host.tree(roots)',
     "ObservationTests.test_sampling_keeps_installers_and_unregistered_app_descendants_in_the_network_verdict"),
    ("R18", "后台静默只查一次", 'window=ALERT_WINDOW, duration=20)', 'window=ALERT_WINDOW)', FAULTS),
    ("R19", "省略对照启动前的系统域任务检查",
     '    check(ctx.host.system_job() is None, "授权对照开始前已经存在系统域任务")\n', '', FAULTS),
    ("R20", "采样不含尚未登记的新 App", '{p["pid"] for p in self.host.app_processes()} | ', '',
     "ObservationTests.test_sampling_keeps_installers_and_unregistered_app_descendants_in_the_network_verdict"),
    ("R21", "忽略无法枚举的包目录", 'unscanned[relative] = error.errno', 'pass',
     "BuildTests.test_bundle_permission_report_marks_directories_it_could_not_scan"),
    ("R22", "丢弃签名校验错误输出", '"stderr": result.stderr.strip()', '"stderr": ""',
     "BuildTests.test_bundle_signature_evidence_keeps_codesign_error"),
    ("Q01", "要求一次性任务仍登记才读取 UID", 'elif submit == 0:', 'elif submit == 0 and result["registered_after"]:', AUTH_RESULT),
    ("Q02", "忽略 SecurityAgent", '            if seen:\n', '            if False:\n', AUTH_RESULT),
    ("Q03", "不归档 UID 原文", '(self.evidence / artifact).write_bytes(raw)', 'pass', AUTH_RESULT),
    ("Q04", "宽日志查询超时覆盖结论", 'result["broad_log_error"] = str(error)',
     'result.update(status="not_completed", broad_log_error=str(error))',
     REHEARSAL + "test_widget_uses_only_the_reload_argument_and_keeps_raw_logs_and_cleanup"),
    ("Q05", "允许注销作业根以外的扩展", '    if foreign:\n', '    if False:\n',
     REHEARSAL + "test_widget_cleanup_scope_refuses_an_owned_path_whose_symlink_leaves_the_job"),
    ("Q06", "授权探测改用不同程序", '@"/usr/bin/id", @"-u"', '@"/usr/bin/whoami"', AUTH_STATIC),
    ("Q07", "删除探测任务 label 前缀限制", '![label hasPrefix:@"com.kitdine.agentdeck.rehearsal-auth."]', 'NO', AUTH_STATIC),
    ("Q08", "取消授权 API 的超时", 'alarm(8);', 'alarm(0);', AUTH_STATIC),
    ("Q09", "将缺少结果的授权调用视为普通结束", '            elif pending:\n', '            elif False:\n', AUTH_RESULT),
    ("Q10", "把真实演练的所有 chronod reload 命中当作处理",
     '        if message == ignored:', '        if "reload" in message.casefold():\n            observed["handled"].append(entry)\n        elif message == ignored:',
     WIDGET_RUN),
    ("Q11", "把 Ignoring 当成拒绝，覆盖真实处理",
     '    if not observed["client"]:', '    if observed["ignored"]:\n        return "negative", observed["ignored"][-1]["message"]\n    if not observed["client"]:',
     WIDGET_SUCCESS),
    ("Q12", "将非 WidgetCenterServer 的处理记录算作阳性",
     r' reason: WidgetCenterServer\)', r' reason: [^)]+\)', WIDGET_SUCCESS),
    ("Q13", "未等 chronod 发现扩展就启动探测",
     'discovery = self.wait_for_widget_discovery(registering, bundle_id, widget_id, parse_log)',
     'discovery = {"time": registering.wall_time, "message": "skipped discovery"}', WIDGET_DIAGNOSTIC),
    ("Q14", "日志谓词漏掉 Ignoring 附带记录",
     ' OR eventMessage BEGINSWITH "Ignoring restricted or unknown extension"', '', WIDGET_RUN),
    ("Q15", "把登记调用前的 chronod 发现当成本轮证据",
     'for entry in parse_log(raw, boundary):', 'for entry in parse_log(raw):', WIDGET_DIAGNOSTIC),
    ("Q17", "把错误级别的处理形态当成阳性",
     'entry.get("level", "").casefold() in {"error", "fault"}', 'False',
     REHEARSAL + "test_error_level_service_log_cannot_confirm_widget_reload"),
    ("Q18", "允许服务端处理记录来自其他 PID", 'elif request and request[1] == str(pid):', 'elif request:', WIDGET_SUCCESS),
    ("Q19", "仅有 Ignoring 就判阳性", '    if observed["handled"]:', '    if observed["handled"] or observed["ignored"]:', WIDGET_RUN),
    ("Q20", "忽略具体 kind 的请求到达记录", 'if dated[1] != "all":', 'if False:', WIDGET_ARRIVAL),
    ("Q21", "把 kind=all 的登记副作用算作请求到达", 'if dated[1] != "all":', 'if True:', WIDGET_ARRIVAL),
    ("Q22", "探测看到 Ignoring 就停止等待处理",
     'if status == "positive" or time.monotonic() >= deadline:',
     'if status == "positive" or observed["ignored"] or time.monotonic() >= deadline:', WIDGET_DIAGNOSTIC),
]


def run(tests, source=None, filename=MODULE):
    """Runs the named tests against one version of the module."""
    with tempfile.TemporaryDirectory() as root:
        scripts = Path(root) / "scripts"
        scripts.mkdir()
        for name in COPIED:
            copy = scripts / name
            copy.parent.mkdir(parents=True, exist_ok=True)
            copy.write_bytes((SCRIPTS / name).read_bytes())
        if source is not None:
            (scripts / filename).write_text(source, encoding="utf-8")
        result = subprocess.run([sys.executable, "-B", scripts / TESTS, *tests], capture_output=True, text=True, timeout=300)
    return result.returncode, result.stderr


def judge(mutation):
    """Returns the problem or the failing assertion reported by the named test."""
    identifier, _, old, new, test = mutation
    filename = OTHER_FILES.get(identifier, MODULE)
    source = (SCRIPTS / filename).read_text(encoding="utf-8")
    if source.count(old) != 1:
        return f"原文出现 {source.count(old)} 次，条目已过期", None
    changed = source.replace(old, new)
    if filename.endswith(".py"):
        try:
            compile(changed, filename, "exec")
        except SyntaxError as error:
            return f"改动后无法编译：{error}", None
    status, output = run([test], changed, filename)
    if status == 0:
        return "没有被发现", None
    lines = output.splitlines()
    fail = next((line for line in lines if line.startswith("FAIL:")), None)
    if any(line.startswith("ERROR:") for line in lines) or not fail:
        return "测试出错而不是判定未通过：" + (lines[-1] if lines else ""), None
    return None, fail


def main(selected):
    known = [mutation[0] for mutation in MUTATIONS]
    if len(set(known)) != len(known) or set(selected) - set(known):
        print(f"重复或未知的编号：{sorted(set(selected) - set(known))}", file=sys.stderr)
        return 2
    chosen = [mutation for mutation in MUTATIONS if not selected or mutation[0] in selected]
    status, output = run(sorted({mutation[4] for mutation in chosen}))
    if status != 0:
        print(f"对照不成立，未改动的模块没有通过：\n{output}", file=sys.stderr)
        return 1
    with ThreadPoolExecutor(4) as pool:
        problems = list(pool.map(judge, chosen))
    for (identifier, title, _, _, _), (problem, fail) in zip(chosen, problems):
        print(f"{identifier} {'漏过' if problem else '发现'} {title}")
        print(problem or fail)
    missed = sum(problem is not None for problem, _ in problems)
    print(f"{len(chosen)} 项反向变异，{len(chosen) - missed} 项被指定的测试发现，{missed} 项漏过；未改动的模块全部通过")
    return 1 if missed else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))

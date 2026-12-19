#!/usr/bin/env bash
set -euo pipefail
trap 'status=$?; echo "check-desktop-refresh-integration.sh: assertion failed at line $LINENO (exit $status)" >&2' ERR

repo_root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
shared="$repo_root/apps/macos/AgentDeckShared"
widget="$repo_root/apps/macos/AgentDeckWidget"
app="$repo_root/apps/macos/AgentDeckApp"
design="$repo_root/docs/specs/cli-design.md"
manual="$repo_root/docs/specs/cli-manual.md"

if rg -n 'reloadAllTimelines' "$app" "$shared" "$widget"; then
  echo "legacy unconditional Widget reload remains" >&2
  exit 1
fi
if rg -n 'Data\(contentsOf:' "$widget"; then
  echo "Widget production retains an unbounded convenience read" >&2
  exit 1
fi
test "$(rg -l 'WidgetCenter\.shared\.reloadTimelines\(ofKind:' "$shared" | wc -l | tr -d ' ')" -eq 1
rg -Fq 'testAutomaticUpdatesWatchOnlyWhileEnabledAndNeverSchedulePeriodically' "$repo_root/apps/macos/AgentDeckTests/DesktopRefreshSchedulerTests.swift"
if rg -n 'fullRefreshInterval|DesktopRefreshScheduler\b|DesktopRefreshSchedulerReason' "$app" "$shared"; then
  echo "a fixed local-data refresh period remains" >&2
  exit 1
fi
rg -Fq 'static let evaluatorInterval: Duration = .seconds(30)' "$shared/DesktopRefreshScheduler.swift"
rg -Fq 'static let minimumRefresh: TimeInterval = 3 * 60' "$widget/WidgetTimeline.swift"
rg -Fq 'static let defaultRefresh: TimeInterval = 4 * 60' "$widget/WidgetTimeline.swift"
rg -Fq 'static let maximumRefresh: TimeInterval = 5 * 60' "$widget/WidgetTimeline.swift"
rg -Fq 'AppGroupSnapshotBytes.readBounded' "$widget/WidgetSnapshot.swift"
rg -Fq 'one-minute refresh interval' "$design"
rg -Uq '^The sandboxed WidgetKit extension registers six kinds and 17 kind/size\ncombinations\.' "$design"
rg -Fq '扩展声明六种小组件、17 种卡片与尺寸组合' "$manual"
rg -Uq 'the\s+operator\s+confirmed\s+that\s+the\s+Quota\s+Client\s+menu\s+included\s+Antigravity' "$design"
rg -Uq 'did\s+not\s+establish\s+how\s+every\s+saved\s+selection\s+survives\s+an\s+upgrade\s+or\s+when\s+WidgetKit\s+will\s+refresh\s+a\s+card' "$design"
rg -Uq '实机确认额度卡的\s+Client\s+下拉列表\s*包含\s+Antigravity' "$manual"
rg -Uq '其他旧版升级路径没有实测，\s*旧卡的选择以系统实际返回的配置为准' "$manual"
if rg -Fq 'macOS approves both host and Widget container access' "$design"; then
  echo "stable design overclaims installed Widget acceptance" >&2
  exit 1
fi
if rg -q '(十五|十七|17[[:blank:]]*)种(配置|卡片与尺寸组合)均渲染真实数据' "$manual"; then
  echo "stable manual overclaims installed Widget rendering" >&2
  exit 1
fi

echo "desktop refresh integration contract: PASS"

import { useLayoutEffect, useRef, useState } from "react";
import { barReading } from "./readability.js";

// 进度条与占比条的候选画法（macos-widget-readability 需求第 2 条）：
//   · 填充宽度等于实际比例，没有最小填充；
//   · 零与未知都没有填充，未知的轨道画成虚线框；
//   · 正值的填充不足一个像素时，在轨道起点外侧加一个不占比例的小刻点。
export function ReadTrack({ value, tone = "model-a", className = "" }) {
  const ref = useRef(null);
  const [subPixel, setSubPixel] = useState(false);
  const known = value != null && !Number.isNaN(value);
  const fill = known ? Math.min(100, Math.max(0, value)) : 0;
  useLayoutEffect(() => {
    const width = ref.current?.clientWidth ?? 0;
    const next = known && value > 0 && (fill / 100) * width < 1;
    setSubPixel((current) => (current === next ? current : next));
  });
  return (
    <div
      className={`rd-track ${className}`.trim()}
      data-rd-track
      data-known={known ? "true" : "false"}
      data-value={known ? value : ""}
      data-subpixel={subPixel ? "true" : undefined}
      aria-hidden="true"
    >
      <div className="rd-track-clip" ref={ref}>
        {known && value > 0 && <i className={`tone-${tone}`} style={{ width: `${fill}%` }} />}
      </div>
      {subPixel && <span className={`rd-tick tone-${tone}`} data-rd-tick />}
    </div>
  );
}

// 读数。正值按现行精度写成 0 时，在旁边标 >0；朗读里说出“大于零”。
export function ReadPercent({ value, format, lang = "zh", className = "", as: Tag = "strong", unknown, ...attributes }) {
  const reading = barReading(value, format);
  const spoken = !reading.known ? (unknown ?? (lang === "zh" ? "未知" : "Unknown"))
    : reading.roundsToZero ? (lang === "zh" ? `大于零，按精度显示为 ${reading.text}` : `Above zero, shown as ${reading.text}`)
      : undefined;
  return (
    <Tag
      {...attributes}
      className={`rd-percent ${className}`.trim()}
      data-rd-percent
      data-value={reading.known ? value : ""}
      data-known={reading.known ? "true" : "false"}
      data-rounds-zero={reading.roundsToZero ? "true" : undefined}
      role={spoken ? "group" : undefined}
      aria-label={spoken}
    >
      <span aria-hidden={spoken ? "true" : undefined}>{reading.text}</span>
      {reading.roundsToZero && <em className="rd-gt0" aria-hidden="true">&gt;0</em>}
    </Tag>
  );
}

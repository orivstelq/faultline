# Faultline inspector design

Faultline is a read-only systems debugging utility. Take cues from Wireshark, Prometheus, pprof, and mitmproxy. Prioritize scanability, exact values, and explicit uncertainty.

| Theme | Canvas | Surface | Text | Border |
| --- | --- | --- | --- | --- |
| Light | `#F6F8FA` | `#FFFFFF` | `#1F2328` | `#D0D7DE` |
| Dark | `#0D1117` | `#161B22` | `#E6EDF3` | `#30363D` |

Follow system color preference. Use system sans-serif for labels and tabular system monospace for data, timestamps, tables, and JSON. Use 1px separators, a 4px spacing scale, and 0–2px corner radii. Aim for a 36–40px utility bar and 26–30px desktop rows. Keep native controls, native scrolling, and visible keyboard focus. Use accessible, theme-specific colors for status and selection.

Use a flat utility bar, a separate execution and verification status line, compact key-value fields, and aligned trace tables. Keep exact client offsets available and label their clock origin. Assertions show recorded IDs and outcomes. Preserve precision in the JSON viewer. Keep tables scrollable within the viewport and retain the current report on import errors.

Skip cards, badges, shadows, gradients, illustrations, decorative icons, motion, oversized numbers, and instructional filler. The interface only displays validated report evidence.

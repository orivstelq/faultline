"use strict";

const byID = (id) => document.getElementById(id);
const SVG = "http://www.w3.org/2000/svg";
const MAX_BYTES = 2 * 1024 * 1024;
const dash = "—";
const codeLabels = {
  overlap_not_observed: "Required client overlap was not observed.",
  dispatch_window_exceeded: "Observed dispatch spread exceeded the required window.",
  delivery_incomplete: "Delivery did not finish. Verification was skipped.",
  delivery_status_mismatch: "At least one delivery returned an unexpected HTTP status.",
  missing_evidence: "At least one assertion could not find its evidence.",
  invalid_json: "Verification evidence could not be read as valid JSON.",
  canceled: "Verification was interrupted.",
};

let rawJSON = "";
let currentReport;
let request;
let selectedBar;
let selectedRow;

function element(tag, text, className) {
  const node = document.createElement(tag);
  if (text !== undefined) node.textContent = text;
  if (className) node.className = className;
  return node;
}

function svg(tag, attrs, text) {
  const node = document.createElementNS(SVG, tag);
  for (const [key, value] of Object.entries(attrs)) node.setAttribute(key, value);
  if (text !== undefined) node.textContent = text;
  return node;
}

function label(code) {
  return code.replaceAll("_", " ");
}

function setResult(id, text, tone) {
  const node = byID(id);
  node.textContent = text;
  node.dataset.tone = tone;
}

function fillList(id, pairs) {
  byID(id).replaceChildren(...pairs.map(([key, value]) => {
    const item = element("div");
    item.append(element("dt", key), element("dd", value));
    return item;
  }));
}

function rows(id, values, render) {
  const fragment = document.createDocumentFragment();
  for (const item of values) fragment.append(render(item));
  byID(id).replaceChildren(fragment);
}

function cell(text, heading = false) {
  const node = element(heading ? "th" : "td", text);
  if (heading) node.scope = "row";
  return node;
}

function chip(code) {
  const node = element("span", label(code), "chip");
  node.dataset.tone = {matched: "good", mismatch: "bad", missing: "warn"}[code] || "neutral";
  return node;
}

// Preserve integers beyond JavaScript's safe number range before parsing the
// validator's canonical JSON. The first alternative consumes strings whole.
function parseReport(text) {
  return JSON.parse(text.replace(/("(?:[^"\\]|\\.)*")|(-?\d{16,})/g,
    (token, quoted) => quoted ? token : JSON.stringify(token)));
}

function timeScale(ns) {
  if (ns < 1000n) return [1n, " ns"];
  if (ns < 1000000n) return [1000n, " µs"];
  if (ns < 1000000000n) return [1000000n, " ms"];
  return [1000000000n, " s"];
}

function timeLabel(value, scale) {
  const ns = BigInt(value);
  const [divisor, unit] = scale || timeScale(ns);
  const rounded = (ns * 100n + divisor / 2n) / divisor;
  const decimal = String(rounded % 100n).padStart(2, "0").replace(/0+$/, "");
  return rounded / 100n + (decimal ? "." + decimal : "") + unit;
}

function timingCell(value) {
  const node = cell(timeLabel(value));
  node.title = value + " ns";
  return node;
}

function renderSummary(report) {
  const {execution_outcome: outcome, verification: verification, counts, plan} = report;
  const [executionText, tone, detail] = {
    completed: ["Completed", "info", "Every planned response body was read."],
    failed: ["Failed", "bad", "Delivery stopped after a runtime failure."],
    incomplete: ["Incomplete", "warn", "Delivery was incomplete."],
    canceled: ["Canceled", "warn", "Execution was interrupted."],
    planned: ["Planned", "neutral", "The schedule was generated without network activity."],
  }[outcome];
  setResult("execution", executionText, tone);
  const reason = report.execution_reason ? " · " + label(report.execution_reason) : "";
  byID("execution-detail").textContent = detail + reason;
  const verdict = verification.verdict;
  setResult("verdict", verdict === "NOT_EVALUATED" ? "NOT EVALUATED" : verdict, {
    PASS: "good", FAIL: "bad", INCONCLUSIVE: "warn", NOT_EVALUATED: "neutral",
  }[verdict]);
  const verdictDetail = codeLabels[verification.reason] || (verification.reason ?
    label(verification.reason) : {
      PASS: "All evaluated checks passed.",
      FAIL: "At least one state assertion mismatched.",
      NOT_EVALUATED: "No verification verdict was produced.",
    }[verdict]);
  byID("verdict-detail").textContent = verdictDetail;
  fillList("run-meta", [
    ["Concurrency", plan.concurrency],
    ["Seed", plan.seed ?? "None"],
    ["Exit code", report.exit_code],
  ]);
  fillList("counts", [
    ["Planned", counts.planned],
    ["Attempted", counts.attempted],
    ["Headers received", counts.headers_received],
    ["Reads complete", counts.reads_completed],
    ["Status mismatches", counts.status_mismatches],
    ["Peak client in-flight", counts.attempted ? report.peak_client_in_flight : dash],
  ]);
}

function renderDeliveries(report) {
  byID("delivery-count").textContent = report.counts.planned;
  rows("delivery-rows", report.deliveries, (delivery) => {
    const d = delivery;
    const row = element("tr", undefined, d.attempted ? "" : "unattempted");
    row.id = "delivery-" + d.sequence;
    const check = cell();
    check.append(chip(d.status_check));
    row.append(
      cell("#" + d.sequence, true),
      cell(d.attempted ? d.dispatch_order : "Unattempted"),
      cell(d.attempted ? d.completion_order : dash),
      cell(d.http_status || (d.attempted ? "Unconfirmed" : dash)),
      d.attempted ? timingCell(d.duration_ns) : cell(dash),
      cell(d.attempted ? (d.read_complete ? "Complete" : "Incomplete") : dash),
      check,
      cell(d.error_code || dash),
    );
    return row;
  });
}

const ASSERTION_PAGE_SIZE = 100;
let assertionPage = 0;

function renderAssertions(verification, counts) {
  const assertions = verification.assertions;
  byID("assertion-count").textContent = assertions.length;
  byID("assertions-empty").hidden = assertions.length !== 0;
  byID("assertion-table").hidden = assertions.length === 0;
  const http = verification.http_status ?
    "Verification HTTP " + verification.http_status + " · Read " + (verification.read_complete ? "complete" : "incomplete") + " · " : "";
  byID("assertion-summary").textContent = http +
    counts.matched + " matched · " + counts.mismatch + " mismatch · " + counts.missing +
    " missing · " + counts.not_evaluated + " not evaluated";
  renderAssertionPage(assertions, 0);
}

function renderAssertionPage(assertions, page) {
  const last = Math.max(0, Math.ceil(assertions.length / ASSERTION_PAGE_SIZE) - 1);
  assertionPage = Math.max(0, Math.min(page, last));
  const start = assertionPage * ASSERTION_PAGE_SIZE;
  const end = Math.min(assertions.length, start + ASSERTION_PAGE_SIZE);
  const table = byID("assertion-table");
  table.scrollTop = 0;
  byID("assertion-pages").hidden = last === 0;
  byID("assertion-range").textContent = (start + 1) + "–" + end + " of " + assertions.length;
  byID("assertion-first").disabled = byID("assertion-prev").disabled = assertionPage === 0;
  byID("assertion-last").disabled = byID("assertion-next").disabled = assertionPage === last;
  rows("assertion-rows", assertions.slice(start, end), (assertion) => {
    const row = element("tr");
    const outcome = cell();
    outcome.append(chip(assertion.outcome));
    row.append(cell("#" + assertion.id, true), outcome);
    return row;
  });
}

for (const [id, getPage] of Object.entries({
  first: () => 0, prev: () => assertionPage - 1, next: () => assertionPage + 1,
  last: (count) => Math.ceil(count / ASSERTION_PAGE_SIZE) - 1,
})) {
  const button = byID("assertion-" + id);
  button.addEventListener("click", () => {
    const items = currentReport.verification.assertions;
    renderAssertionPage(items, getPage(items.length));
    if (button.disabled) byID("assertion-" + (assertionPage === 0 ? "next" : "prev")).focus();
  });
}

function renderPlan(plan) {
  const metadata = [
    ["Order", plan.order], ["Delay mode", plan.delay_mode], ["Initial delay", timeLabel(plan.initial_delay_ns)],
    ["Between batches", timeLabel(plan.between_batches_ns)],
  ];
  if (plan.delay_mode === "jitter") metadata.push(["Max jitter", timeLabel(plan.max_jitter_ns)]);
  fillList("plan-meta", metadata);
  rows("plan-rows", plan.entries, (entry) => {
    const row = element("tr");
    row.append(cell("#" + entry.sequence, true), cell(entry.id), cell(entry.batch), timingCell(entry.delay_ns));
    return row;
  });
}

function selectInterval(delivery, bar) {
  if (selectedBar) {
    selectedBar.classList.remove("active");
    selectedBar.setAttribute("tabindex", "-1");
    selectedBar.setAttribute("aria-pressed", "false");
  }
  if (selectedRow) selectedRow.classList.remove("active");
  selectedBar = bar;
  bar.classList.add("active");
  bar.setAttribute("tabindex", "0");
  bar.setAttribute("aria-pressed", "true");
  selectedRow = byID("delivery-" + delivery.sequence);
  selectedRow.classList.add("active");
  byID("interval").textContent = intervalDetails(delivery);
}

function intervalDetails(d) {
  return "#" + d.sequence + " · " + d.dispatch_offset_ns + " → " +
    d.completion_offset_ns + " ns · " + d.duration_ns + " ns duration";
}

function renderTimeline(report, keepSelection = false) {
  const previous = keepSelection ? selectedBar?.dataset.sequence : undefined;
  const restoreFocus = previous && document.activeElement === selectedBar;
  const graph = byID("timeline");
  const attempts = report.deliveries.filter((d) => d.attempted);
  graph.replaceChildren();
  selectedBar = null;
  selectedRow = null;
  byID("timeline-scroll").hidden = attempts.length === 0;
  const placeholder = byID("timeline-empty");
  placeholder.hidden = attempts.length !== 0;
  placeholder.textContent = report.execution_outcome === "planned" ?
    "Planned deliveries are listed in the Plan tab." : "No delivery attempts were recorded.";
  byID("interval").textContent = attempts.length ?
    "Max batch dispatch spread: " + timeLabel(report.max_batch_dispatch_spread_ns) : "No observed timing.";
  const markerLegend = byID("short-intervals");
  markerLegend.hidden = true;
  if (!attempts.length) return;

  const end = attempts.reduce((max, d) => {
    const offset = BigInt(d.completion_offset_ns);
    return offset > max ? offset : max;
  }, 0n);
  const width = Math.max(250, byID("timeline-scroll").clientWidth);
  const narrow = width < 550;
  const left = narrow ? 34 : 59;
  const right = width - (narrow ? 80 : 90);
  const tickCount = end < 4n ? Math.max(1, Number(end)) : (narrow ? 2 : 4);
  const scale = timeScale(end);
  const height = 39 + attempts.length * 27;
  const x = (ns) => end === 0n ? left : left + (right - left) * Number(ns) / Number(end);
  graph.setAttribute("viewBox", "0 0 " + width + " " + height);
  const items = document.createDocumentFragment();
  for (let i = 0; i <= (end === 0n ? 0 : tickCount); i++) {
    const offset = end * BigInt(i) / BigInt(tickCount);
    const position = left + (end === 0n ? 0 : (right - left) * i / tickCount);
    items.append(
      svg("line", {x1: position, x2: position, y1: 29, y2: height - 8, class: "grid"}),
      svg("text", {x: position, y: 18, class: "tick", "text-anchor": i ? "middle" : "start"}, timeLabel(offset, scale)),
    );
  }
  items.append(svg("line", {x1: left, x2: right, y1: 29, y2: 29, class: "axis"}));
  const bars = [];
  let restored;
  for (const [index, d] of attempts.entries()) {
    const y = 46 + index * 27;
    const start = x(d.dispatch_offset_ns);
    const finish = x(d.completion_offset_ns);
    const description = intervalDetails(d);
    items.append(
      svg("line", {x1: left, x2: right, y1: y, y2: y, class: "track"}),
      svg("text", {x: narrow ? 7 : 13, y: y + 4, class: "lane"}, "#" + d.sequence),
      svg("text", {x: right + 12, y: y + 4, class: "tick"}, timeLabel(d.duration_ns)),
    );
    const isPoint = finish - start < 2;
    if (isPoint) markerLegend.hidden = false;
    const shape = isPoint ? {cx: (start + finish) / 2, cy: y, r: 2.5} :
      {x: start, y: y - 6, width: finish - start, height: 12, rx: 2};
    const bar = svg(isPoint ? "circle" : "rect", {
      ...shape, class: "interval" + (d.error_code ? " failed" : ""),
      tabindex: index === 0 ? 0 : -1, "data-sequence": d.sequence,
      role: "button", "aria-label": description, "aria-pressed": "false",
    });
    if (previous === String(d.sequence)) restored = [d, bar];
    bar.append(svg("title", {}, description));
    bar.addEventListener("click", () => selectInterval(d, bar));
    bar.addEventListener("keydown", (event) => {
      if (event.key === "Enter" || event.key === " ") {
        event.preventDefault();
        selectInterval(d, bar);
      } else if (event.key === "ArrowDown" || event.key === "ArrowUp") {
        event.preventDefault();
        const next = Math.max(0, Math.min(bars.length - 1, index + (event.key === "ArrowDown" ? 1 : -1)));
        selectInterval(attempts[next], bars[next]);
        bars[next].focus();
      }
    });
    bars.push(bar);
    items.append(bar);
  }
  graph.append(items);
  if (restored) {
    bars[0].setAttribute("tabindex", "-1");
    selectInterval(...restored);
    if (restoreFocus) restored[1].focus({preventScroll: true});
  }
}

function showReport(text, filename) {
  const report = parseReport(text);
  currentReport = report;
  rawJSON = text;
  byID("raw-source").textContent = rawJSON;
  byID("copy-result").textContent = "";
  byID("source").textContent = filename || "Report supplied on startup";
  renderSummary(report);
  renderDeliveries(report);
  renderAssertions(report.verification, report.counts.assertions);
  renderPlan(report.plan);
  byID("report").hidden = false;
  byID("empty").hidden = true;
  renderTimeline(report);
  updateScrollHints();
  byID("report-footer").textContent = "Report schema " + report.schema_version +
    " · Planner " + report.planner_version + " · Faultline " + report.faultline_version;
}

function updateScrollHints() {
  for (const table of document.querySelectorAll("[data-scroll-hint]")) {
    byID(table.dataset.scrollHint).hidden = table.scrollWidth <= table.clientWidth;
  }
}

let resizeFrame;
let lastWidth = document.documentElement.clientWidth;
window.addEventListener("resize", () => {
  if (resizeFrame !== undefined) return;
  resizeFrame = requestAnimationFrame(() => {
    resizeFrame = undefined;
    const width = document.documentElement.clientWidth;
    if (currentReport && width !== lastWidth) {
      renderTimeline(currentReport, true);
      updateScrollHints();
    }
    lastWidth = width;
  });
});

function notice(message, kind = "error") {
  const banner = byID("status");
  banner.textContent = kind === "error" && currentReport ?
    message + " The previous report is still displayed." : message;
  banner.dataset.kind = kind;
  banner.hidden = !message;
}

async function loadReport(file) {
  if (request) request.abort();
  const pending = new AbortController();
  request = pending;
  if (file && file.size > MAX_BYTES) {
    notice("Report is larger than 2 MiB. Choose a smaller Faultline JSON report.");
    return;
  }
  if (file) notice("Validating report…", "progress");
  try {
    const response = await fetch(file ? "/api/validate" : "/api/report", file ? {
      method: "POST", headers: {"Content-Type": "application/json"}, body: file, signal: pending.signal,
    } : {signal: pending.signal});
    if (pending.signal.aborted) return;
    if (response.status === 204) return;
    if (!response.ok) {
      notice({
        400: "Invalid report. Choose a JSON report generated by Faultline.",
        413: "Report is larger than 2 MiB. Choose a smaller Faultline JSON report.",
        422: "Incompatible report. Its schema or planner version is unsupported.",
        503: "The inspector is busy. Try opening the report again.",
      }[response.status] || "Could not load the report.");
      return;
    }
    const text = await response.text();
    if (!pending.signal.aborted) {
      showReport(text, file && file.name);
      notice(file ? "Report loaded." : "", "success");
    }
  } catch (error) {
    if (error.name !== "AbortError") notice("Could not load the report. Check the local inspector and try again.");
  }
}

byID("choose").addEventListener("click", () => byID("file").click());
byID("file").addEventListener("change", (event) => {
  const [file] = event.target.files;
  if (file) loadReport(file);
  event.target.value = "";
});

const dropTarget = byID("drop-target");
let dragDepth = 0;
function draggingFiles(event) {
  return event.dataTransfer && event.dataTransfer.types.includes("Files");
}
document.addEventListener("dragenter", (event) => {
  if (!draggingFiles(event)) return;
  event.preventDefault();
  dragDepth++;
  dropTarget.hidden = false;
});
document.addEventListener("dragover", (event) => {
  if (!draggingFiles(event)) return;
  event.preventDefault();
  event.dataTransfer.dropEffect = "copy";
});
document.addEventListener("dragleave", () => {
  if (dragDepth > 0 && --dragDepth === 0) dropTarget.hidden = true;
});
document.addEventListener("drop", (event) => {
  if (!draggingFiles(event)) return;
  event.preventDefault();
  dragDepth = 0;
  dropTarget.hidden = true;
  const files = event.dataTransfer.files;
  if (files.length === 1) loadReport(files[0]);
  else if (files.length > 1) notice("Drop one report at a time.");
});

const tabs = Array.from(document.querySelectorAll('[role="tab"]'));
function showTab(tab) {
  for (const item of tabs) {
    const selected = item === tab;
    item.setAttribute("aria-selected", String(selected));
    item.tabIndex = selected ? 0 : -1;
    byID(item.getAttribute("aria-controls")).hidden = !selected;
  }
  updateScrollHints();
}
for (const [index, tab] of tabs.entries()) {
  tab.addEventListener("click", () => showTab(tab));
  tab.addEventListener("keydown", (event) => {
    const next = {
      ArrowLeft: (index + tabs.length - 1) % tabs.length,
      ArrowRight: (index + 1) % tabs.length,
      Home: 0, End: tabs.length - 1,
    }[event.key];
    if (next === undefined) return;
    event.preventDefault();
    showTab(tabs[next]);
    tabs[next].focus();
  });
}

byID("copy").addEventListener("click", async () => {
  try {
    await navigator.clipboard.writeText(rawJSON);
    byID("copy-result").textContent = "Copied";
  } catch {
    const source = byID("raw-source");
    source.focus();
    const range = document.createRange();
    range.selectNodeContents(source);
    const selection = window.getSelection();
    selection.removeAllRanges();
    selection.addRange(range);
    byID("copy-result").textContent = "JSON selected. Use your browser’s copy shortcut.";
  }
});

loadReport();

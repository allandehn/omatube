var COMMANDS = [
  { cmd: "/help", desc: "Show commands and keyboard shortcuts" },
  { cmd: "/queue", desc: "Switch to active playback queue" },
  { cmd: "/history", desc: "Open watched history archive" },
  { cmd: "/history clear", desc: "Clear history (or /history clear 1w)" },
  { cmd: "/autoplay", desc: "Toggle autoplay (or /autoplay on|off)" },
  { cmd: "/mono", desc: "Switch live player to mono" },
  { cmd: "/stereo", desc: "Switch live player to stereo" },
  { cmd: "/pause", desc: "Toggle pause on live player" },
  { cmd: "/next", desc: "Next track (or /next [url] to play next)" },
  { cmd: "/prev", desc: "Previous track in queue" },
  { cmd: "/add", desc: "Queue URL (or clipboard if omitted)" },
  { cmd: "/clear", desc: "Clear the active playback queue" }
];

function cleanText(raw, fallback) {
  var s = raw === undefined || raw === null ? "" : String(raw);
  s = s.replace(/[\x00-\x1f\x7f-\x9f]+/g, " ").replace(/ {2,}/g, " ").trim();
  if (!s) return fallback || "";
  return s;
}

function isSafePromptPath(path, expectedBase) {
  if (typeof path !== "string" || path.indexOf("..") !== -1) return false;
  var m = path.match(/^\/tmp\/omatube-prompt-[A-Za-z0-9._-]+\/(selection|done)$/);
  if (!m) return false;
  return !expectedBase || m[1] === expectedBase;
}

function glyphForSource(source, kind) {
  if (kind === "playlist") return "󰐑";
  var src = String(source || "").toLowerCase();
  if (src === "youtube_music") return "󰝚";
  if (src === "youtube") return "󰗃";
  if (src === "x") return "𝕏";
  return "󰐊";
}

function formatPos(sec) {
  var total = Math.floor(Number(sec) || 0);
  if (total < 0) total = 0;
  var h = Math.floor(total / 3600);
  var rem = total % 3600;
  var m = Math.floor(rem / 60);
  var s = rem % 60;
  if (h > 0) return m > 0 ? (h + "h " + m + "m") : (h + "h");
  if (m > 0) return s > 0 ? (m + "m " + s + "s") : (m + "m");
  return s + "s";
}

function formatDuration(sec) {
  var total = Math.floor((Number(sec) || 0) + 0.5);
  if (total < 0) total = 0;
  var h = Math.floor(total / 3600);
  var rem = total % 3600;
  var m = Math.floor(rem / 60);
  var s = rem % 60;
  if (h > 0 && m > 0) return h + "h " + m + "m";
  if (h > 0) return h + "h";
  if (m > 0) return m + "m";
  return s + "s";
}

function formatAgo(playedAt, nowSec) {
  var ts = Number(playedAt) || 0;
  if (ts <= 0) return "";
  var ref = (nowSec !== undefined && nowSec !== null) ? Number(nowSec) : (Date.now() / 1000);
  var delta = Math.max(0, ref - ts);
  if (delta < 60) return "just now";
  if (delta < 3600) return Math.floor(delta / 60) + "m ago";
  if (delta < 86400) return Math.floor(delta / 3600) + "h ago";
  if (delta < 2 * 86400) return "Yesterday";
  if (delta < 30 * 86400) return Math.floor(delta / 86400) + "d ago";
  var d = new Date(ts * 1000);
  var y = d.getFullYear();
  var mo = ("0" + (d.getMonth() + 1)).slice(-2);
  var da = ("0" + d.getDate()).slice(-2);
  return y + "-" + mo + "-" + da;
}

function formatProgressMeta(pos, dur, finished, watchedLabel) {
  var p = Number(pos) || 0;
  var d = (dur !== undefined && dur !== null && Number(dur) > 0) ? Number(dur) : 0;
  if (finished) {
    return d > 0 ? ((watchedLabel || "Watched") + " · " + formatDuration(d)) : (watchedLabel || "Watched");
  }
  if (p >= 5 && d > 0) {
    var left = Math.max(0, d - p);
    return formatPos(p) + " (" + formatDuration(left) + " left)";
  }
  if (p >= 5) return formatPos(p);
  if (d > 0) return formatDuration(d);
  return "";
}

function matchesFilter(needle, haystackA, haystackB) {
  var q = String(needle || "").trim().toLowerCase();
  if (!q) return true;
  var tokens = q.split(/\s+/);
  var combined = (String(haystackA || "") + " " + String(haystackB || "")).toLowerCase();
  for (var i = 0; i < tokens.length; i++) {
    if (tokens[i] && combined.indexOf(tokens[i]) === -1) return false;
  }
  return true;
}

function isCommandInput(filterText) {
  return String(filterText || "").trim().indexOf("/") === 0;
}

function filterCommands(filterText) {
  var raw = String(filterText || "").trim().toLowerCase();
  if (raw.indexOf("/") !== 0) return [];
  var out = [];
  for (var i = 0; i < COMMANDS.length; i++) {
    var c = COMMANDS[i];
    if (raw === "/" || c.cmd.indexOf(raw) === 0 || raw.indexOf(c.cmd + " ") === 0 || c.desc.toLowerCase().indexOf(raw.slice(1)) !== -1) {
      out.push({
        rowKind: "command",
        glyph: "󰘳",
        label: c.cmd,
        subtext: c.desc,
        active: false,
        completion: c.cmd,
        nodeId: "",
        trackId: "",
        url: "",
        itemCount: 0,
        source: "command"
      });
    }
  }
  return out;
}

function parseSlashCommand(filterText) {
  var trimmed = String(filterText || "").trim();
  if (trimmed.indexOf("/") !== 0) return null;
  if (trimmed === "/history clear" || trimmed.indexOf("/history clear ") === 0) {
    return {
      cmd: "/history clear",
      arg: trimmed.slice("/history clear".length).trim(),
      raw: trimmed
    };
  }
  var sp = trimmed.indexOf(" ");
  if (sp < 0) {
    return { cmd: trimmed.toLowerCase(), arg: "", raw: trimmed };
  }
  return {
    cmd: trimmed.slice(0, sp).toLowerCase(),
    arg: trimmed.slice(sp + 1).trim(),
    raw: trimmed
  };
}

function findNode(queueState, nodeId) {
  if (!queueState || !Array.isArray(queueState.nodes) || !nodeId) return null;
  for (var i = 0; i < queueState.nodes.length; i++) {
    if (queueState.nodes[i] && queueState.nodes[i].id === nodeId) return queueState.nodes[i];
  }
  return null;
}

function buildQueueRows(queueState, filterText, labels) {
  var out = [];
  if (!queueState || !Array.isArray(queueState.nodes)) return out;
  var activeNodeId = String(queueState.active_node_id || "");
  var formatTrackCount = (labels && labels.formatTrackCount) || function(n) { return n + (n === 1 ? " track" : " tracks"); };
  var expandingLabel = (labels && labels.expanding) || "Expanding…";
  var playingLabel = (labels && labels.playing) || "Playing";

  for (var i = 0; i < queueState.nodes.length; i++) {
    var n = queueState.nodes[i];
    if (!n) continue;
    var isPl = n.kind === "playlist";
    var items = Array.isArray(n.items) ? n.items : [];
    var isActive = activeNodeId !== "" && n.id === activeNodeId;
    var title = cleanText(n.title, cleanText(n.url, "Untitled"));
    var parts = [];
    if (isPl) {
      parts.push(formatTrackCount(items.length));
      if (isActive && items.length > 0) {
        var cur = Math.max(0, Math.min(items.length - 1, Number(n.current_index) || 0)) + 1;
        parts.push(playingLabel + " " + cur + "/" + items.length);
      }
      if (n.expanding) parts.push(expandingLabel);
    } else {
      var meta = formatProgressMeta(n.pos, n.duration, false, "");
      if (meta) parts.push(meta);
    }
    if (parts.length === 0) {
      parts.push(n.source === "x" ? "X" : (n.source === "youtube_music" ? "YouTube Music" : "YouTube"));
    }
    var subtext = parts.join(" · ");
    if (!matchesFilter(filterText, title, n.url + " " + subtext)) continue;

    out.push({
      rowKind: isPl ? "playlist" : "video",
      glyph: isActive ? "▶" : glyphForSource(n.source, n.kind),
      label: title,
      subtext: subtext,
      active: isActive,
      nodeId: String(n.id || ""),
      trackId: "",
      url: String(n.url || ""),
      itemCount: items.length,
      source: String(n.source || "other"),
      completion: ""
    });
  }
  return out;
}

function buildFolderRows(node, activeNodeId, activeTrackId, filterText) {
  var out = [];
  if (!node || !Array.isArray(node.items)) return out;
  var isActiveNode = String(activeNodeId || "") === String(node.id || "");
  for (var i = 0; i < node.items.length; i++) {
    var tr = node.items[i];
    if (!tr) continue;
    var isActive = isActiveNode && String(activeTrackId || "") === String(tr.id || "");
    var title = cleanText(tr.title, cleanText(tr.url, "Track " + (i + 1)));
    var meta = formatProgressMeta(tr.pos, tr.duration, false, "");
    var prefix = (i + 1) + "/" + node.items.length;
    var subtext = meta ? (prefix + " · " + meta) : prefix;
    if (!matchesFilter(filterText, title, tr.url + " " + subtext)) continue;

    out.push({
      rowKind: "track",
      glyph: isActive ? "▶" : glyphForSource(tr.source || node.source, "video"),
      label: title,
      subtext: subtext,
      active: isActive,
      nodeId: String(node.id || ""),
      trackId: String(tr.id || ""),
      url: String(tr.url || ""),
      itemCount: 0,
      source: String(tr.source || node.source || "youtube"),
      completion: ""
    });
  }
  return out;
}

function buildHistoryRows(historyList, filterText, nowSec, labels) {
  var out = [];
  if (!Array.isArray(historyList)) return out;
  var watchedLabel = (labels && labels.watched) || "Watched";
  for (var i = 0; i < historyList.length; i++) {
    var e = historyList[i];
    if (!e || !e.url) continue;
    var title = cleanText(e.title, cleanText(e.url, "Video"));
    var parts = [];
    var meta = formatProgressMeta(e.pos, e.duration, !!e.finished, watchedLabel);
    if (meta) parts.push(meta);
    var ago = formatAgo(e.played_at, nowSec);
    if (ago) parts.push(ago);
    if (parts.length === 0) parts.push(e.source === "x" ? "X" : "YouTube");
    var subtext = parts.join(" · ");
    if (!matchesFilter(filterText, title, e.url + " " + subtext)) continue;

    out.push({
      rowKind: "history",
      glyph: glyphForSource(e.source, "video"),
      label: title,
      subtext: subtext,
      active: false,
      nodeId: "",
      trackId: "",
      url: String(e.url || ""),
      itemCount: 0,
      source: String(e.source || "youtube"),
      completion: ""
    });
  }
  return out;
}

function buildHelpRows(filterText) {
  var base = [
    { label: "Enter / Click", subtext: "Play selected video/track, open playlist folder, or run /command", completion: "" },
    { label: "Shift+Enter", subtext: "Play highlighted playlist folder immediately", completion: "" },
    { label: "→ / ←", subtext: "Open playlist folder / return to Queue breadcrumb", completion: "" },
    { label: "Del", subtext: "Remove video/track/history immediately (asks confirmation on playlist folders)", completion: "" },
    { label: "/ + Tab", subtext: "Filter slash commands and autocomplete", completion: "" }
  ];
  for (var i = 0; i < COMMANDS.length; i++) {
    base.push({
      label: COMMANDS[i].cmd,
      subtext: COMMANDS[i].desc,
      completion: COMMANDS[i].cmd
    });
  }
  var out = [];
  for (var j = 0; j < base.length; j++) {
    if (!matchesFilter(filterText, base[j].label, base[j].subtext)) continue;
    out.push({
      rowKind: "help",
      glyph: base[j].completion ? "󰘳" : "󰌌",
      label: base[j].label,
      subtext: base[j].subtext,
      active: false,
      nodeId: "",
      trackId: "",
      url: "",
      itemCount: 0,
      source: "help",
      completion: base[j].completion
    });
  }
  return out;
}

function buildPlaylistPromptRows(labels) {
  return [
    {
      rowKind: "prompt",
      glyph: "1",
      label: (labels && labels.promptPlaylist) || "Whole playlist (starting at this video)",
      subtext: (labels && labels.promptPlaylistSub) || "Queue all tracks and start playback immediately",
      value: "playlist",
      active: false,
      nodeId: "",
      trackId: "",
      url: "",
      itemCount: 0,
      source: "playlist",
      completion: ""
    },
    {
      rowKind: "prompt",
      glyph: "2",
      label: (labels && labels.promptVideo) || "Just this video",
      subtext: (labels && labels.promptVideoSub) || "Open only the linked video without queueing the playlist",
      value: "video",
      active: false,
      nodeId: "",
      trackId: "",
      url: "",
      itemCount: 0,
      source: "youtube",
      completion: ""
    }
  ];
}

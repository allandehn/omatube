var COMMANDS = [
  { cmd: "/help", desc: "Show this Help" },
  { cmd: "/queue", desc: "Back to the Queue" },
  { cmd: "/history", desc: "Open watched history archive" },
  { cmd: "/history clear", desc: "Clear history (or /history clear 1w)" },
  { cmd: "/autoplay", desc: "Toggle autoplay (or /autoplay on|off)" },
  { cmd: "/mono", desc: "Switch live player to mono" },
  { cmd: "/stereo", desc: "Switch live player to stereo" },
  { cmd: "/hide", desc: "Hide player window (audio-only)" },
  { cmd: "/show", desc: "Show and focus player window (video)" },
  { cmd: "/pause", desc: "Toggle pause on live player" },
  { cmd: "/next", desc: "Next track (/next [url])" },
  { cmd: "/prev", desc: "Previous track in queue" },
  { cmd: "/add", desc: "Queue URL (or clipboard)" },
  { cmd: "/clear", desc: "Clear the Queue" }
];

var HELP_SECTIONS = [
  {
    title: "PLAYBACK",
    rows: [
      { caps: ["Space"], sep: "", desc: "Play or pause the current video", cmd: "" },
      { caps: ["Enter", "Click"], sep: " / ", desc: "Play from saved position, open folder, or run /command", cmd: "" },
      { caps: ["Shift", "Enter"], sep: " + ", desc: "Play highlighted folder now", cmd: "" },
      { caps: ["Del"], sep: "", desc: "Remove item (asks first for playlist folders)", cmd: "" }
    ]
  },
  {
    title: "NAVIGATION",
    rows: [
      { caps: ["↑", "↓"], sep: " ", desc: "Move selection", cmd: "" },
      { caps: ["→"], sep: "", desc: "Open playlist folder", cmd: "" },
      { caps: ["←"], sep: "", desc: "Return to Queue", cmd: "" },
      { caps: ["?"], sep: "", desc: "Show Help", cmd: "/help" },
      { caps: ["/history"], sep: "", desc: "Open watched history archive", cmd: "/history" },
      { caps: ["Esc"], sep: "", desc: "Back to Queue, or close the console", cmd: "" }
    ]
  },
  {
    title: "COMMANDS",
    rows: [
      { caps: ["/", "Tab"], sep: " + ", desc: "Complete /commands", cmd: "" },
      { caps: ["/help"], sep: "", desc: "Show this Help", cmd: "/help" },
      { caps: ["/queue"], sep: "", desc: "Back to the Queue", cmd: "/queue" },
      { caps: ["/history clear"], sep: "", desc: "Clear history (or /history clear 1w)", cmd: "/history clear" },
      { caps: ["/autoplay"], sep: "", desc: "Toggle autoplay (or /autoplay on|off)", cmd: "/autoplay" },
      { caps: ["/mono"], sep: "", desc: "Switch live player to mono", cmd: "/mono" },
      { caps: ["/stereo"], sep: "", desc: "Switch live player to stereo", cmd: "/stereo" },
      { caps: ["/hide"], sep: "", desc: "Hide player window (audio-only)", cmd: "/hide" },
      { caps: ["/show"], sep: "", desc: "Show and focus player window (video)", cmd: "/show" },
      { caps: ["/pause"], sep: "", desc: "Toggle pause on live player", cmd: "/pause" },
      { caps: ["/next"], sep: "", desc: "Next track (/next [url])", cmd: "/next" },
      { caps: ["/prev"], sep: "", desc: "Previous track in queue", cmd: "/prev" },
      { caps: ["/add"], sep: "", desc: "Queue URL (or clipboard)", cmd: "/add" },
      { caps: ["/clear"], sep: "", desc: "Clear the Queue", cmd: "/clear" }
    ]
  }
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

function sourceLabel(source) {
  var src = String(source || "").toLowerCase();
  if (src === "youtube_music") return "YT Music";
  if (src === "youtube") return "YouTube";
  if (src === "x") return "X";
  return "Video";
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

function formatClockTime(playedAt) {
  var ts = Number(playedAt) || 0;
  if (ts <= 0) return "";
  var d = new Date(ts * 1000);
  var hh = ("0" + d.getHours()).slice(-2);
  var mm = ("0" + d.getMinutes()).slice(-2);
  return hh + ":" + mm;
}

function formatDateHeading(playedAt, nowSec) {
  var ts = Number(playedAt) || 0;
  if (ts <= 0) return "EARLIER";
  var ref = (nowSec !== undefined && nowSec !== null) ? Number(nowSec) : (Date.now() / 1000);
  var itemDate = new Date(ts * 1000);
  var nowDate = new Date(ref * 1000);

  var itemDay = new Date(itemDate.getFullYear(), itemDate.getMonth(), itemDate.getDate()).getTime();
  var todayDay = new Date(nowDate.getFullYear(), nowDate.getMonth(), nowDate.getDate()).getTime();
  var dayDiff = Math.round((todayDay - itemDay) / 86400000);
  if (dayDiff <= 0) return "TODAY";
  if (dayDiff === 1) return "YESTERDAY";

  var weekdays = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
  var wd = weekdays[itemDate.getDay()];
  var y = itemDate.getFullYear();
  var mo = ("0" + (itemDate.getMonth() + 1)).slice(-2);
  var da = ("0" + itemDate.getDate()).slice(-2);
  return wd + " " + y + "-" + mo + "-" + da;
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

function formatProgressMeta(pos, dur, finished, watchedLabel, inStyle) {
  var p = Number(pos) || 0;
  var d = (dur !== undefined && dur !== null && Number(dur) > 0) ? Number(dur) : 0;
  if (finished) {
    return d > 0 ? ((watchedLabel || "Watched") + " · " + formatDuration(d)) : (watchedLabel || "Watched");
  }
  if (p >= 5 && d > 0) {
    var left = Math.max(0, d - p);
    return formatPos(p) + (inStyle ? " in" : "") + " (" + formatDuration(left) + " left)";
  }
  if (p >= 5) return formatPos(p) + (inStyle ? " in" : "");
  if (d > 0) return formatDuration(d);
  return "";
}

function computeProgressRatio(pos, dur, finished) {
  if (finished) return 1.0;
  var p = Number(pos) || 0;
  var d = (dur !== undefined && dur !== null && Number(dur) > 0) ? Number(dur) : 0;
  if (d > 0 && p > 0) {
    return Math.max(0, Math.min(1, p / d));
  }
  return 0;
}

function formatPlayerMeta(source, pos, dur, isHidden) {
  var parts = [sourceLabel(source)];
  if (isHidden) parts.push("Hidden");
  var p = Math.max(0, Number(pos) || 0);
  var d = (dur !== undefined && dur !== null && Number(dur) > 0) ? Number(dur) : 0;
  if (d > 0) {
    parts.push(formatPos(p) + " / " + formatPos(d));
    var left = Math.max(0, d - p);
    parts.push(formatDuration(left) + " left");
  } else if (p > 0) {
    parts.push(formatPos(p));
  }
  return parts.join(" · ");
}

function resolveAutoplayPill(configData) {
  return (configData && configData.autoplay === false) ? "single" : "autoplay";
}

function resolveAudioPill(playerData, configData) {
  if (playerData && playerData.running) {
    var ch = String(playerData["audio-channels"] || "").toLowerCase().trim();
    if (ch === "mono") return "mono";
    if (ch !== "") return "stereo";
  }
  if (configData && String(configData.audio || "").toLowerCase().trim() === "mono") {
    return "mono";
  }
  return "stereo";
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
  return String(filterText || "").indexOf("/") === 0;
}

function commandGhostSuffix(filterText, selectedCompletion) {
  var raw = String(filterText || "");
  var comp = String(selectedCompletion || "");
  if (!raw || raw.indexOf("/") !== 0 || !comp) return "";
  if (comp.length <= raw.length) return "";
  if (comp.toLowerCase().indexOf(raw.toLowerCase()) === 0) {
    return comp.slice(raw.length);
  }
  return "";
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
        glyph: "",
        label: c.cmd,
        subtext: c.desc,
        clockTime: "",
        active: false,
        completion: c.cmd,
        nodeId: "",
        trackId: "",
        url: "",
        itemCount: 0,
        source: "command",
        progress: 0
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
    if (isActive) parts.push(playingLabel);
    if (isPl) {
      parts.push("Playlist");
      parts.push(sourceLabel(n.source));
      parts.push(formatTrackCount(items.length));
      if (isActive && items.length > 0) {
        var cur = Math.max(0, Math.min(items.length - 1, Number(n.current_index) || 0)) + 1;
        parts.push(cur + "/" + items.length);
      }
      if (n.expanding) parts.push(expandingLabel);
    } else {
      parts.push(sourceLabel(n.source));
      var meta = formatProgressMeta(n.pos, n.duration, false, "", false);
      if (meta) parts.push(meta);
    }
    var subtext = parts.join(" · ");
    if (!matchesFilter(filterText, title, n.url + " " + subtext)) continue;

    out.push({
      rowKind: isPl ? "playlist" : "video",
      glyph: isActive ? "▶" : glyphForSource(n.source, n.kind),
      label: title,
      subtext: subtext,
      clockTime: "",
      active: isActive,
      nodeId: String(n.id || ""),
      trackId: "",
      url: String(n.url || ""),
      itemCount: items.length,
      source: String(n.source || "other"),
      completion: "",
      progress: isPl ? 0 : computeProgressRatio(n.pos, n.duration, false)
    });
  }
  return out;
}

function buildFolderRows(node, activeNodeId, activeTrackId, filterText, labels) {
  var out = [];
  if (!node || !Array.isArray(node.items)) return out;
  var isActiveNode = String(activeNodeId || "") === String(node.id || "");
  var playingLabel = (labels && labels.playing) || "Playing";
  for (var i = 0; i < node.items.length; i++) {
    var tr = node.items[i];
    if (!tr) continue;
    var isActive = isActiveNode && String(activeTrackId || "") === String(tr.id || "");
    var title = cleanText(tr.title, cleanText(tr.url, "Track " + (i + 1)));
    var parts = [];
    if (isActive) parts.push(playingLabel);
    parts.push((i + 1) + "/" + node.items.length);
    parts.push(sourceLabel(tr.source || node.source));
    var meta = formatProgressMeta(tr.pos, tr.duration, false, "", false);
    if (meta) parts.push(meta);
    var subtext = parts.join(" · ");
    if (!matchesFilter(filterText, title, tr.url + " " + subtext)) continue;

    out.push({
      rowKind: "track",
      glyph: isActive ? "▶" : glyphForSource(tr.source || node.source, "video"),
      label: title,
      subtext: subtext,
      clockTime: "",
      active: isActive,
      nodeId: String(node.id || ""),
      trackId: String(tr.id || ""),
      url: String(tr.url || ""),
      itemCount: 0,
      source: String(tr.source || node.source || "youtube"),
      completion: "",
      progress: computeProgressRatio(tr.pos, tr.duration, false)
    });
  }
  return out;
}

function buildHistoryRows(historyList, filterText, nowSec, labels, playingURL) {
  var out = [];
  if (!Array.isArray(historyList)) return out;
  var watchedLabel = (labels && labels.watched) || "Watched";
  var exclude = String(playingURL || "").trim();

  var sorted = [];
  for (var i = 0; i < historyList.length; i++) {
    var item = historyList[i];
    if (!item || !item.url) continue;
    if (exclude && String(item.url).trim() === exclude) continue;
    sorted.push(item);
  }
  sorted.sort(function(a, b) {
    return (Number(b.played_at) || 0) - (Number(a.played_at) || 0);
  });

  var lastHeading = "";
  for (var j = 0; j < sorted.length; j++) {
    var e = sorted[j];
    var title = cleanText(e.title, cleanText(e.url, "Video"));
    var parts = [sourceLabel(e.source)];
    var meta = formatProgressMeta(e.pos, e.duration, !!e.finished, watchedLabel, true);
    if (meta) parts.push(meta);
    var subtext = parts.join(" · ");
    if (!matchesFilter(filterText, title, e.url + " " + subtext)) continue;

    var heading = formatDateHeading(e.played_at, nowSec);
    if (heading !== lastHeading) {
      lastHeading = heading;
      out.push({
        rowKind: "section",
        glyph: "",
        label: heading,
        subtext: "",
        clockTime: "",
        active: false,
        nodeId: "",
        trackId: "",
        url: "",
        itemCount: 0,
        source: "section",
        completion: "",
        progress: 0
      });
    }

    out.push({
      rowKind: "history",
      glyph: glyphForSource(e.source, "video"),
      label: title,
      subtext: subtext,
      clockTime: formatClockTime(e.played_at),
      active: false,
      nodeId: "",
      trackId: "",
      url: String(e.url || ""),
      itemCount: 0,
      source: String(e.source || "youtube"),
      completion: "",
      progress: computeProgressRatio(e.pos, e.duration, !!e.finished)
    });
  }
  return out;
}

function findPlayingRowIndex(rows) {
  if (!Array.isArray(rows) || rows.length === 0) return -1;
  for (var i = 0; i < rows.length; i++) {
    if (rows[i] && rows[i].active === true && rows[i].rowKind !== "section") return i;
  }
  return firstSelectableIndex(rows);
}

function firstSelectableIndex(rows) {
  if (!Array.isArray(rows)) return -1;
  for (var i = 0; i < rows.length; i++) {
    if (rows[i] && rows[i].rowKind !== "section") return i;
  }
  return -1;
}

function lastSelectableIndex(rows) {
  if (!Array.isArray(rows)) return -1;
  for (var i = rows.length - 1; i >= 0; i--) {
    if (rows[i] && rows[i].rowKind !== "section") return i;
  }
  return -1;
}

function nextSelectableIndex(rows, current, delta) {
  if (!Array.isArray(rows) || rows.length === 0) return -1;
  var first = firstSelectableIndex(rows);
  if (first < 0) return -1;
  if (current < 0 || current >= rows.length) return first;
  if (delta === 0) return rows[current].rowKind !== "section" ? current : first;

  var dir = delta > 0 ? 1 : -1;
  var steps = Math.abs(delta);
  var idx = current;
  var lastGood = rows[current].rowKind !== "section" ? current : first;
  while (steps > 0) {
    idx += dir;
    if (idx < 0 || idx >= rows.length) break;
    if (rows[idx] && rows[idx].rowKind !== "section") {
      lastGood = idx;
      steps--;
    }
  }
  return lastGood;
}

function buildPlaylistPromptRows(labels) {
  return [
    {
      rowKind: "prompt",
      glyph: "1",
      label: (labels && labels.promptPlaylist) || "Whole playlist (starting at this video)",
      subtext: (labels && labels.promptPlaylistSub) || "Queue all tracks and start playback immediately",
      clockTime: "",
      value: "playlist",
      active: false,
      nodeId: "",
      trackId: "",
      url: "",
      itemCount: 0,
      source: "playlist",
      completion: "",
      progress: 0
    },
    {
      rowKind: "prompt",
      glyph: "2",
      label: (labels && labels.promptVideo) || "Just this video",
      subtext: (labels && labels.promptVideoSub) || "Open only the linked video without queueing the playlist",
      clockTime: "",
      value: "video",
      active: false,
      nodeId: "",
      trackId: "",
      url: "",
      itemCount: 0,
      source: "youtube",
      completion: "",
      progress: 0
    }
  ];
}

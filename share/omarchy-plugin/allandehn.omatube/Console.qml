import Quickshell
import Quickshell.Io
import Quickshell.Wayland
import QtQuick
import qs.Commons
import qs.Commons as Commons
import qs.Ui
import "ConsoleModel.js" as ConsoleModel

Item {
  id: root

  property bool opened: false
  property string mode: "console"      // "console" | "playlist-prompt"
  property string viewMode: "queue"    // "queue" | "folder" | "history" | "help"
  property string openNodeId: ""
  property string filterText: ""
  property int selectedIndex: -1
  property bool cursorActive: true
  property bool initialSelectionPending: false

  property var queueData: ({ version: 1, active_node_id: "", active_track_id: "", nodes: [] })
  property var historyData: []
  property var playerData: ({ running: false })
  property var configData: ({ autoplay: true, single_instance: true, audio: "default", hide_player: false })
  property var currentRows: []
  property bool stateLoading: false
  property bool stateReady: false
  property double liveElapsedOffset: 0

  property string promptUrl: ""
  property string promptSelectionFile: ""
  property string promptDoneFile: ""
  property bool promptResolved: false

  property bool confirmOpen: false
  property double confirmOpenedAt: 0
  property int confirmSelectedIndex: 1 // Default focus on destructive button (Remove / Clear)
  property string confirmTitle: ""
  property string confirmMessage: ""
  property string confirmNote: ""
  property string confirmButtonText: ""
  property string confirmKind: ""      // "delete-folder" | "clear-queue" | "clear-history"
  property string confirmNodeId: ""
  property string confirmAge: ""

  property string statusNotice: ""

  Commons.Translations { id: strings; directory: Qt.resolvedUrl("i18n") }

  property color background: Commons.Color.menu.background
  property color foreground: Commons.Color.menu.text
  property color mutedColor: Commons.Color.muted
  property color accentColor: Commons.Color.accent
  property color urgentColor: Commons.Color.urgent
  property color border: Commons.Color.menu.border
  property var borderSpec: Border.surfaceSpec("menu", "border", border, Math.max(1, Style.space(2)))
  property color scrim: Commons.Color.menu.scrim
  property color selectedBackground: Commons.Color.menu.selectedBackground
  property color selectedText: Commons.Color.menu.selectedText
  property color lighterFill: Util.alpha(foreground, 0.06)
  readonly property int cornerRadius: Style.cornerRadius
  property string fontFamily: Style.font.menuFamily

  property int contentMargin: Style.space(18)
  property int topAreaHeight: Style.space(86)
  property int footerHeight: Style.space(42)
  property int contentSpacing: Style.space(10)
  property int rowHeight: Math.max(Style.space(64), Style.font.heading + Style.font.body + Style.space(32))
  property int cardWidth: root.mode === "playlist-prompt"
    ? Math.min(Style.space(620), panel.width - Style.gapsOut * 2)
    : Math.min(Style.space(940), panel.width - Style.gapsOut * 2)
  property int cardHeight: root.mode === "playlist-prompt"
    ? Math.min(
        contentMargin * 2 + Style.space(8) + topAreaHeight + contentSpacing * 2 + rowHeight * 2 + Style.space(12) + footerHeight,
        panel.height - Style.gapsOut * 2
      )
    : Math.min(Style.space(680), panel.height - Style.gapsOut * 2)

  readonly property var activeFolderNode: ConsoleModel.findNode(root.queueData, root.openNodeId)
  readonly property bool inCommandMode: root.mode === "console" && ConsoleModel.isCommandInput(root.filterText)
  readonly property bool inSearchMode: root.mode === "console" && root.filterText.length > 0 && !root.inCommandMode
  readonly property bool inInputMode: root.inCommandMode || root.inSearchMode

  readonly property string playingURL: {
    var activeNode = ConsoleModel.findNode(root.queueData, root.queueData ? root.queueData.active_node_id : "")
    if (activeNode) {
      if (activeNode.kind === "playlist" && Array.isArray(activeNode.items)) {
        var tid = String(root.queueData.active_track_id || "")
        for (var i = 0; i < activeNode.items.length; i++) {
          if (activeNode.items[i] && String(activeNode.items[i].id || "") === tid) {
            return String(activeNode.items[i].url || "")
          }
        }
      } else {
        return String(activeNode.url || "")
      }
    }
    if (root.playerData && root.playerData.running && root.playerData.path) {
      return String(root.playerData.path)
    }
    return ""
  }

  readonly property var playingNode: {
    var n = ConsoleModel.findNode(root.queueData, root.queueData ? root.queueData.active_node_id : "")
    return n || null
  }

  readonly property var playingTrack: {
    var n = root.playingNode
    if (!n || n.kind !== "playlist" || !Array.isArray(n.items) || n.items.length === 0) return null
    var tid = String(root.queueData.active_track_id || "")
    for (var i = 0; i < n.items.length; i++) {
      if (n.items[i] && String(n.items[i].id || "") === tid) return n.items[i]
    }
    var idx = Math.max(0, Math.min(n.items.length - 1, Number(n.current_index) || 0))
    return n.items[idx]
  }

  readonly property string playerTitle: {
    if (root.playerData && root.playerData.running) {
      var mt = ConsoleModel.cleanText(root.playerData["media-title"] || "", "")
      if (mt) return mt
    }
    if (root.playingTrack) return ConsoleModel.cleanText(root.playingTrack.title, "")
    if (root.playingNode) return ConsoleModel.cleanText(root.playingNode.title, "")
    return strings.t("console.nothingPlaying")
  }

  readonly property string playerSource: {
    if (root.playingTrack && root.playingTrack.source) return String(root.playingTrack.source)
    if (root.playingNode && root.playingNode.source) return String(root.playingNode.source)
    return "youtube"
  }

  readonly property double playerDuration: {
    if (root.playerData && root.playerData.running && Number(root.playerData.duration) > 0) {
      return Number(root.playerData.duration)
    }
    if (root.playingTrack && Number(root.playingTrack.duration) > 0) return Number(root.playingTrack.duration)
    if (root.playingNode && Number(root.playingNode.duration) > 0) return Number(root.playingNode.duration)
    return 0
  }

  readonly property double playerElapsed: {
    var base = 0
    if (root.playerData && root.playerData.running && root.playerData["time-pos"] !== undefined) {
      base = Math.max(0, Number(root.playerData["time-pos"]) || 0)
    } else if (root.playingTrack && Number(root.playingTrack.pos) > 0) {
      base = Number(root.playingTrack.pos)
    } else if (root.playingNode && Number(root.playingNode.pos) > 0) {
      base = Number(root.playingNode.pos)
    }
    var eff = base + root.liveElapsedOffset
    if (root.playerDuration > 0 && eff > root.playerDuration) return root.playerDuration
    return Math.max(0, eff)
  }

  readonly property double playerProgressRatio: root.playerDuration > 0 ? Math.max(0, Math.min(1, root.playerElapsed / root.playerDuration)) : 0
  readonly property bool playerIsPaused: root.playerData && root.playerData.running ? !!root.playerData.pause : true
  readonly property bool playerIsHidden: {
    if (root.playerData && root.playerData.running && root.playerData.vid !== undefined) {
      return root.playerData.vid === false
    }
    return !!(root.configData && root.configData.hide_player)
  }
  readonly property string autoplayPillText: ConsoleModel.resolveAutoplayPill(root.configData)
  readonly property string audioPillText: ConsoleModel.resolveAudioPill(root.playerData, root.configData)

  readonly property string playerMetaLine: {
    if (!root.playingNode && !(root.playerData && root.playerData.running)) {
      return root.playerIsHidden ? strings.t("console.hiddenAudioOnly") : ""
    }
    return ConsoleModel.formatPlayerMeta(root.playerSource, root.playerElapsed, root.playerDuration, root.playerIsHidden)
  }

  readonly property string ghostSuffix: {
    if (!root.inCommandMode) return ""
    var comp = ""
    if (root.selectedIndex >= 0 && root.selectedIndex < displayModel.count) {
      comp = String(displayModel.get(root.selectedIndex).completion || "")
    } else if (displayModel.count > 0) {
      comp = String(displayModel.get(0).completion || "")
    }
    return ConsoleModel.commandGhostSuffix(root.filterText, comp)
  }

  readonly property int historyVisibleCount: {
    var n = 0
    for (var i = 0; i < root.currentRows.length; i++) {
      if (root.currentRows[i] && root.currentRows[i].rowKind === "history") n++
    }
    return n
  }

  readonly property var footerLines: {
    if (root.mode === "playlist-prompt") {
      return [[
        { k: "1 / enter", d: "whole playlist" },
        { k: "2", d: "just this video" },
        { k: "esc", d: "cancel" }
      ]]
    }
    return [[
      { k: "space", d: "play/pause" },
      { k: "enter", d: "play/open" },
      { k: "?", d: "help" }
    ]]
  }

  ListModel { id: displayModel }

  Timer {
    id: statusTimer
    interval: 3000
    repeat: false
    onTriggered: root.statusNotice = ""
  }

  Timer {
    id: progressTickTimer
    interval: 1000
    repeat: true
    running: root.opened && root.mode === "console" && root.viewMode === "queue" && !root.inInputMode && root.playerData && root.playerData.running && !root.playerData.pause
    onTriggered: root.liveElapsedOffset += 1
  }

  function showStatus(msg) {
    root.statusNotice = ConsoleModel.cleanText(msg, "")
    if (root.statusNotice) statusTimer.restart()
  }

  function open(payloadJson) {
    var payload = ({})
    try {
      if (payloadJson && String(payloadJson).trim() !== "") {
        var parsed = JSON.parse(String(payloadJson))
        if (parsed && typeof parsed === "object") payload = parsed
      }
    } catch (e) {}

    var nextMode = payload.mode === "playlist-prompt" ? "playlist-prompt" : "console"
    if (nextMode === "console" && payload.toggle === true && root.opened && root.mode === "console") {
      root.close()
      return
    }
    if (root.mode === "playlist-prompt" && !root.promptResolved) {
      root.finishPrompt("")
    }

    root.confirmOpen = false
    root.statusNotice = ""
    root.mode = nextMode
    root.filterText = ""
    if (filterInput.text !== "") filterInput.text = ""
    root.cursorActive = true
    root.selectedIndex = 0
    root.liveElapsedOffset = 0

    if (nextMode === "playlist-prompt") {
      var sel = String(payload.selectionFile || "")
      var done = String(payload.doneFile || "")
      var sameDir = sel.slice(0, sel.lastIndexOf("/")) === done.slice(0, done.lastIndexOf("/"))
      root.promptUrl = String(payload.url || "")
      if (sameDir && ConsoleModel.isSafePromptPath(sel, "selection") && ConsoleModel.isSafePromptPath(done, "done")) {
        root.promptSelectionFile = sel
        root.promptDoneFile = done
      } else {
        root.promptSelectionFile = ""
        root.promptDoneFile = ""
      }
      root.promptResolved = false
      root.initialSelectionPending = false
      root.opened = true
      root.rebuildDisplay()
      Qt.callLater(function() { keyCatcher.forceActiveFocus() })
      return
    }

    root.openNodeId = ""
    root.viewMode = payload.view === "history" ? "history" : "queue"
    root.initialSelectionPending = (root.viewMode === "queue")
    root.opened = true
    root.rebuildDisplay()
    root.refreshState()
    Qt.callLater(function() { filterInput.forceActiveFocus() })
  }

  function close() {
    root.confirmOpen = false
    if (root.mode === "playlist-prompt" && !root.promptResolved) {
      root.finishPrompt("")
      return
    }
    root.opened = false
    root.filterText = ""
    if (filterInput.text !== "") filterInput.text = ""
    root.openNodeId = ""
    root.initialSelectionPending = false
  }

  function toggle() {
    if (root.opened) root.close()
    else root.open('{"mode":"console","view":"queue"}')
  }

  function setFilter(nextText) {
    var str = String(nextText || "")
    if (root.filterText === str) return
    root.filterText = str
    if (filterInput.text !== str) filterInput.text = str
    root.selectedIndex = -1
    root.cursorActive = true
    root.rebuildDisplay()
  }

  function openHelp() {
    root.openNodeId = ""
    root.viewMode = "help"
    root.filterText = ""
    if (filterInput.text !== "") filterInput.text = ""
    helpFlick.contentY = 0
    root.rebuildDisplay()
  }

  function refreshState() {
    if (stateProc.running) stateProc.running = false
    root.stateLoading = true
    stateProc.running = true
  }

  function runAction(args, closeAfter, statusMsg) {
    if (!Array.isArray(args) || args.length === 0) return
    if (statusMsg) root.showStatus(statusMsg)
    if (closeAfter) {
      Quickshell.execDetached(args)
      root.close()
      return
    }
    if (actionProc.running) actionProc.running = false
    actionProc.pendingStatus = statusMsg || ""
    actionProc.command = args
    actionProc.running = true
  }

  function finishPrompt(value) {
    if (root.promptResolved) {
      root.opened = false
      return
    }
    root.promptResolved = true
    root.opened = false
    if (root.promptDoneFile) {
      Quickshell.execDetached([
        "sh", "-c",
        'printf "%s\\n" "$1" > "$2" && : > "$3"',
        "omatube-prompt",
        String(value || ""),
        root.promptSelectionFile,
        root.promptDoneFile
      ])
    }
  }

  function rebuildDisplay() {
    var rows = []
    if (root.mode === "playlist-prompt") {
      rows = ConsoleModel.buildPlaylistPromptRows({
        promptPlaylist: strings.t("console.promptPlaylist"),
        promptPlaylistSub: strings.t("console.promptPlaylistSub"),
        promptVideo: strings.t("console.promptVideo"),
        promptVideoSub: strings.t("console.promptVideoSub")
      })
    } else if (root.inCommandMode) {
      rows = ConsoleModel.filterCommands(root.filterText)
    } else if (root.viewMode === "help") {
      rows = []
    } else if (root.viewMode === "history") {
      rows = ConsoleModel.buildHistoryRows(root.historyData, root.filterText, null, {
        watched: strings.t("console.watched")
      }, root.playingURL)
    } else if (root.viewMode === "folder") {
      var folderNode = root.activeFolderNode
      if (!folderNode) {
        root.viewMode = "queue"
        root.openNodeId = ""
      } else {
        rows = ConsoleModel.buildFolderRows(
          folderNode,
          root.queueData ? root.queueData.active_node_id : "",
          root.queueData ? root.queueData.active_track_id : "",
          root.filterText,
          { playing: strings.t("console.playing") }
        )
      }
    }

    if (root.mode === "console" && !root.inCommandMode && root.viewMode === "queue") {
      rows = ConsoleModel.buildQueueRows(root.queueData, root.filterText, {
        formatTrackCount: function(n) {
          return strings.tn("console.trackCount", n).arg(Commons.I18n.formatNumber(n))
        },
        expanding: strings.t("console.expanding"),
        playing: strings.t("console.playing")
      })
    }

    root.currentRows = rows
    displayModel.clear()
    for (var i = 0; i < rows.length; i++) {
      displayModel.append(rows[i])
    }

    if (rows.length === 0) {
      root.selectedIndex = -1
      return
    }

    if (root.initialSelectionPending && root.viewMode === "queue" && !root.inInputMode) {
      root.selectedIndex = ConsoleModel.findPlayingRowIndex(rows)
      root.initialSelectionPending = false
    } else if (root.selectedIndex < 0 || root.selectedIndex >= rows.length || rows[root.selectedIndex].rowKind === "section") {
      root.selectedIndex = root.inCommandMode
        ? ConsoleModel.firstSelectableIndex(rows)
        : (root.viewMode === "queue" && !root.inInputMode ? ConsoleModel.findPlayingRowIndex(rows) : ConsoleModel.firstSelectableIndex(rows))
    }

    if (root.selectedIndex >= 0 && root.selectedIndex < displayModel.count) {
      resultList.positionViewAtIndex(root.selectedIndex, ListView.Contain)
    }
  }

  function select(delta) {
    if (root.viewMode === "help" && !root.inInputMode) {
      var stepPx = Style.space(52) * delta
      var maxY = Math.max(0, helpFlick.contentHeight - helpFlick.height)
      helpFlick.contentY = Math.max(0, Math.min(maxY, helpFlick.contentY + stepPx))
      return
    }
    if (root.currentRows.length === 0) return
    root.cursorActive = true
    var next = ConsoleModel.nextSelectableIndex(root.currentRows, root.selectedIndex, delta)
    if (next >= 0) {
      root.selectedIndex = next
      resultList.positionViewAtIndex(next, ListView.Contain)
    }
  }

  function selectAbsolute(isEnd) {
    if (root.viewMode === "help" && !root.inInputMode) {
      helpFlick.contentY = isEnd ? Math.max(0, helpFlick.contentHeight - helpFlick.height) : 0
      return
    }
    if (root.currentRows.length === 0) return
    root.cursorActive = true
    var next = isEnd ? ConsoleModel.lastSelectableIndex(root.currentRows) : ConsoleModel.firstSelectableIndex(root.currentRows)
    if (next >= 0) {
      root.selectedIndex = next
      resultList.positionViewAtIndex(next, ListView.Contain)
    }
  }

  function goBack() {
    if (root.filterText) {
      root.setFilter("")
      return
    }
    if (root.mode === "playlist-prompt") {
      root.finishPrompt("")
      return
    }
    if (root.viewMode === "folder" || root.viewMode === "history" || root.viewMode === "help") {
      root.openNodeId = ""
      root.viewMode = "queue"
      root.initialSelectionPending = true
      root.rebuildDisplay()
      return
    }
    root.close()
  }

  function enterFolder(nodeId) {
    root.openNodeId = String(nodeId || "")
    root.viewMode = "folder"
    root.filterText = ""
    if (filterInput.text !== "") filterInput.text = ""
    root.selectedIndex = -1
    root.rebuildDisplay()
  }

  function openConfirmDialog(kind, title, msg, note, btnText, nodeId, age) {
    root.confirmKind = kind
    root.confirmTitle = title
    root.confirmMessage = msg
    root.confirmNote = note
    root.confirmButtonText = btnText
    root.confirmNodeId = nodeId || ""
    root.confirmAge = age || ""
    root.confirmSelectedIndex = 1 // Default focus on destructive Remove/Clear button
    root.confirmOpenedAt = Date.now()
    root.confirmOpen = true
  }

  function executeParsedCommand(parsed) {
    if (!parsed) return
    switch (parsed.cmd) {
      case "/help":
        root.openHelp()
        return
      case "/queue":
        root.openNodeId = ""
        root.viewMode = "queue"
        root.initialSelectionPending = true
        root.filterText = ""
        if (filterInput.text !== "") filterInput.text = ""
        root.rebuildDisplay()
        root.refreshState()
        return
      case "/history":
        root.openNodeId = ""
        root.viewMode = "history"
        root.filterText = ""
        if (filterInput.text !== "") filterInput.text = ""
        root.selectedIndex = -1
        root.rebuildDisplay()
        root.refreshState()
        return
      case "/history clear":
        root.openConfirmDialog(
          "clear-history",
          strings.t("console.confirmClearHistoryTitle"),
          parsed.arg ? strings.t("console.confirmClearHistoryAge").arg(parsed.arg) : strings.t("console.confirmClearHistory"),
          strings.t("console.confirmClearHistoryNote"),
          strings.t("console.clearAction"),
          "",
          parsed.arg
        )
        return
      case "/autoplay":
        var arg = parsed.arg.toLowerCase()
        if (arg !== "on" && arg !== "off") arg = "toggle"
        root.setFilter("")
        root.runAction(["omatube", "config", "set", "autoplay", arg], false, "")
        return
      case "/mono":
        root.setFilter("")
        root.runAction(["omatube", "config", "set", "audio", "mono"], false, "Audio: mono")
        return
      case "/stereo":
        root.setFilter("")
        root.runAction(["omatube", "config", "set", "audio", "stereo"], false, "Audio: stereo")
        return
      case "/hide":
      case "/audio":
        root.setFilter("")
        root.runAction(["omatube", "player", "hide"], false, "Player hidden (audio-only)")
        return
      case "/show":
      case "/video":
        root.setFilter("")
        root.runAction(["omatube", "player", "show"], true, "")
        return
      case "/pause":
        root.setFilter("")
        root.runAction(["omatube", "player", "toggle-pause"], false, "")
        return
      case "/next":
        root.setFilter("")
        if (parsed.arg) root.runAction(["omatube", "--play-next", "--", parsed.arg], false, "")
        else root.runAction(["omatube", "queue", "next"], false, "")
        return
      case "/prev":
        root.setFilter("")
        root.runAction(["omatube", "queue", "prev"], false, "")
        return
      case "/add":
        root.setFilter("")
        if (parsed.arg) root.runAction(["omatube", "--queue", "--", parsed.arg], false, "")
        else root.runAction(["omatube", "--queue"], false, "")
        return
      case "/clear":
        root.openConfirmDialog(
          "clear-queue",
          strings.t("console.confirmClearQueueTitle"),
          strings.t("console.confirmClearQueue"),
          strings.t("console.confirmClearQueueNote"),
          strings.t("console.clearAction"),
          "",
          ""
        )
        return
      default:
        root.showStatus("Unknown command: " + parsed.cmd + " (try /help)")
        return
    }
  }

  function autocompleteSelectedCommand() {
    if (displayModel.count <= 0) return false
    var idx = root.selectedIndex >= 0 ? root.selectedIndex : 0
    var row = displayModel.get(idx)
    if (!row || !row.completion) return false
    root.setFilter(row.completion)
    return true
  }

  function activateIndex(index, playFolderDirect) {
    if (root.mode === "playlist-prompt") {
      if (index === 0) root.finishPrompt("playlist")
      else if (index === 1) root.finishPrompt("video")
      return
    }

    if (root.inCommandMode) {
      var parsed = ConsoleModel.parseSlashCommand(root.filterText)
      var row = (index >= 0 && index < displayModel.count) ? displayModel.get(index) : null
      var exact = !!(parsed && (parsed.cmd === "/audio" || parsed.cmd === "/video"))
      for (var i = 0; !exact && i < ConsoleModel.COMMANDS.length; i++) {
        if (parsed && parsed.cmd === ConsoleModel.COMMANDS[i].cmd) {
          exact = true
          break
        }
      }
      if (!exact && row && row.completion) {
        root.executeParsedCommand({ cmd: row.completion, arg: "", raw: row.completion })
      } else {
        root.executeParsedCommand(parsed)
      }
      return
    }

    if (index < 0 || index >= displayModel.count) return
    var item = displayModel.get(index)
    if (!item || item.rowKind === "section") return

    if (item.rowKind === "playlist") {
      if (playFolderDirect) {
        root.runAction(["omatube", "queue", "play", item.nodeId], true, "")
      } else {
        root.enterFolder(item.nodeId)
      }
      return
    }
    if (item.rowKind === "video") {
      root.runAction(["omatube", "queue", "play", item.nodeId], true, "")
      return
    }
    if (item.rowKind === "track") {
      root.runAction(["omatube", "queue", "play", item.nodeId, item.trackId], true, "")
      return
    }
    if (item.rowKind === "history") {
      root.runAction(["omatube", item.url], true, "")
      return
    }
  }

  function removeIndex(index) {
    if (root.mode !== "console" || root.inCommandMode) return
    if (index < 0 || index >= displayModel.count) return
    var item = displayModel.get(index)
    if (!item || item.rowKind === "section") return

    if (item.rowKind === "playlist") {
      var countText = strings.tn("console.trackCount", item.itemCount).arg(Commons.I18n.formatNumber(item.itemCount))
      root.openConfirmDialog(
        "delete-folder",
        strings.t("console.confirmFolderTitle"),
        strings.t("console.confirmDeleteFolder").arg(item.label).arg(countText),
        strings.t("console.confirmFolderNote"),
        strings.t("console.deleteAction"),
        item.nodeId,
        ""
      )
      return
    }
    if (item.rowKind === "video") {
      root.runAction(["omatube", "queue", "remove", item.nodeId], false, "")
      return
    }
    if (item.rowKind === "track") {
      root.runAction(["omatube", "queue", "remove", item.nodeId, item.trackId], false, "")
      return
    }
    if (item.rowKind === "history") {
      root.runAction(["omatube", "history", "remove", item.url], false, "")
      return
    }
  }

  function confirmDialogAccepted() {
    var kind = root.confirmKind
    var nodeId = root.confirmNodeId
    var age = root.confirmAge
    root.confirmOpen = false
    root.confirmKind = ""
    root.confirmNodeId = ""
    root.confirmAge = ""

    if (kind === "delete-folder" && nodeId) {
      root.runAction(["omatube", "queue", "remove", nodeId], false, "")
    } else if (kind === "clear-queue") {
      root.setFilter("")
      root.runAction(["omatube", "queue", "clear"], false, "")
    } else if (kind === "clear-history") {
      root.setFilter("")
      if (age) root.runAction(["omatube", "--history-clear", age], false, "")
      else root.runAction(["omatube", "--history-clear"], false, "")
    }
    Qt.callLater(function() { filterInput.forceActiveFocus() })
  }

  Process {
    id: stateProc
    command: ["omatube", "console-state", "--json"]
    stdout: StdioCollector {
      waitForEnd: true
      onStreamFinished: {
        root.stateLoading = false
        try {
          var parsed = JSON.parse(String(text || "{}"))
          if (parsed && typeof parsed === "object") {
            root.queueData = parsed.queue || ({ version: 1, nodes: [] })
            root.historyData = Array.isArray(parsed.history) ? parsed.history : []
            root.playerData = parsed.player || ({ running: false })
            root.configData = parsed.config || ({ autoplay: true })
            root.liveElapsedOffset = 0
            root.stateReady = true
            root.rebuildDisplay()
          }
        } catch (e) {}
      }
    }
    onExited: function() {
      root.stateLoading = false
    }
  }

  Process {
    id: actionProc
    property string pendingStatus: ""
    stdout: StdioCollector {
      waitForEnd: true
      onStreamFinished: {
        var out = ConsoleModel.cleanText(text, "")
        if (out && !actionProc.pendingStatus) actionProc.pendingStatus = out
      }
    }
    stderr: StdioCollector {
      waitForEnd: true
      onStreamFinished: {
        var errText = ConsoleModel.cleanText(text, "")
        if (errText && !actionProc.pendingStatus) actionProc.pendingStatus = errText
      }
    }
    onExited: function() {
      if (actionProc.pendingStatus) root.showStatus(actionProc.pendingStatus)
      actionProc.pendingStatus = ""
      root.refreshState()
    }
  }

  OverlayWindow {
    id: panel
    shown: root.opened
    WlrLayershell.namespace: "allandehn-omatube"

    Rectangle {
      anchors.fill: parent
      color: root.scrim
    }

    MouseArea {
      anchors.fill: parent
      onClicked: root.close()
    }

    BorderSurface {
      id: card
      width: root.cardWidth
      height: root.cardHeight
      radius: root.cornerRadius
      anchors.centerIn: parent
      color: root.background
      borderSpec: root.borderSpec
      padding: root.contentMargin

      MouseArea { anchors.fill: parent; onClicked: {} }

      Item {
        id: keyCatcher
        anchors.fill: parent
        z: root.confirmOpen ? 30 : 0
        focus: true

        Keys.priority: Keys.BeforeItem
        Keys.onPressed: function(event) {
          if (root.confirmOpen) {
            if (event.key === Qt.Key_Escape) {
              root.confirmOpen = false
              Qt.callLater(function() { filterInput.forceActiveFocus() })
              event.accepted = true
            } else if (event.key === Qt.Key_Left || event.key === Qt.Key_Right || event.key === Qt.Key_Tab || event.key === Qt.Key_Backtab || event.text === "h" || event.text === "l") {
              root.confirmSelectedIndex = root.confirmSelectedIndex === 0 ? 1 : 0
              event.accepted = true
            } else if (event.key === Qt.Key_Return || event.key === Qt.Key_Enter) {
              if (event.isAutoRepeat || (Date.now() - root.confirmOpenedAt) < 300) {
                event.accepted = true
                return
              }
              if (root.confirmSelectedIndex === 0) {
                root.confirmOpen = false
                Qt.callLater(function() { filterInput.forceActiveFocus() })
              } else {
                root.confirmDialogAccepted()
              }
              event.accepted = true
            }
            return
          }

          if (root.mode === "playlist-prompt") {
            if (event.key === Qt.Key_Escape) {
              root.finishPrompt("")
              event.accepted = true
            } else if (event.key === Qt.Key_1) {
              root.finishPrompt("playlist")
              event.accepted = true
            } else if (event.key === Qt.Key_2) {
              root.finishPrompt("video")
              event.accepted = true
            } else if (event.key === Qt.Key_Up) {
              root.select(-1)
              event.accepted = true
            } else if (event.key === Qt.Key_Down) {
              root.select(1)
              event.accepted = true
            } else if (event.key === Qt.Key_Return || event.key === Qt.Key_Enter) {
              root.activateIndex(root.selectedIndex, false)
              event.accepted = true
            }
            return
          }

          var navKey = Util.readingKey(event, false)

          if (event.key === Qt.Key_Escape) {
            root.goBack()
            event.accepted = true
          } else if (root.filterText === "" && event.key === Qt.Key_Space) {
            root.runAction(["omatube", "player", "toggle-pause"], false, "")
            event.accepted = true
          } else if (root.filterText === "" && event.text === "?") {
            if (root.viewMode === "help") root.goBack()
            else root.openHelp()
            event.accepted = true
          } else if (root.filterText === "" && event.text === "/") {
            root.setFilter("/")
            event.accepted = true
          } else if (Util.editsFilter(event, root.filterText)) {
            root.setFilter(Util.editedFilter(event, root.filterText))
            event.accepted = true
          } else if (event.key === Qt.Key_Backspace && !root.filterText) {
            root.goBack()
            event.accepted = true
          } else if (event.key === Qt.Key_Tab && root.inCommandMode) {
            root.autocompleteSelectedCommand()
            event.accepted = true
          } else if (navKey === Qt.Key_Left && !root.inInputMode) {
            if (root.viewMode !== "queue") root.goBack()
            event.accepted = true
          } else if (navKey === Qt.Key_Right && !root.inInputMode && root.viewMode === "queue") {
            if (root.selectedIndex >= 0 && root.selectedIndex < displayModel.count) {
              var sel = displayModel.get(root.selectedIndex)
              if (sel && sel.rowKind === "playlist") root.enterFolder(sel.nodeId)
            }
            event.accepted = true
          } else if (event.key === Qt.Key_Delete && !root.inCommandMode && root.viewMode !== "help") {
            root.removeIndex(root.selectedIndex)
            event.accepted = true
          } else if (event.key === Qt.Key_Up) {
            root.select(-1)
            event.accepted = true
          } else if (event.key === Qt.Key_Down) {
            root.select(1)
            event.accepted = true
          } else if (event.key === Qt.Key_PageUp) {
            root.select(-6)
            event.accepted = true
          } else if (event.key === Qt.Key_PageDown) {
            root.select(6)
            event.accepted = true
          } else if (event.key === Qt.Key_Home) {
            root.selectAbsolute(false)
            event.accepted = true
          } else if (event.key === Qt.Key_End) {
            root.selectAbsolute(true)
            event.accepted = true
          } else if (event.key === Qt.Key_Return || event.key === Qt.Key_Enter) {
            if (event.isAutoRepeat) {
              event.accepted = true
              return
            }
            var shiftHeld = (event.modifiers & Qt.ShiftModifier) !== 0
            root.activateIndex(root.selectedIndex, shiftHeld)
            event.accepted = true
          }
        }
      }

      Column {
        anchors.fill: parent
        anchors.topMargin: card.contentTopInset
        anchors.rightMargin: card.contentRightInset
        anchors.bottomMargin: card.contentBottomInset
        anchors.leftMargin: card.contentLeftInset
        spacing: root.contentSpacing

        // Fixed-height top area (player / header / search / command line)
        Item {
          id: topArea
          width: parent.width
          height: root.topAreaHeight

          // 1. Player header (Queue, unfiltered)
          Item {
            anchors.fill: parent
            z: root.inInputMode ? 0 : 1
            visible: root.mode === "console" && root.viewMode === "queue" && !root.inInputMode

            BorderSurface {
              id: playTile
              width: Style.space(52)
              height: Style.space(52)
              anchors.left: parent.left
              anchors.verticalCenter: parent.verticalCenter
              radius: root.cornerRadius
              color: root.lighterFill
              borderSpec: Border.flat(Util.alpha(root.border, 0.25), 1)
              padding: 0

              Text {
                textFormat: Text.PlainText
                anchors.centerIn: parent
                text: (root.playerData && root.playerData.running && !root.playerIsPaused) ? "⏸" : "▶"
                color: root.accentColor
                font.family: root.fontFamily
                font.pixelSize: Style.font.heading
              }

              MouseArea {
                anchors.fill: parent
                cursorShape: Qt.PointingHandCursor
                onClicked: if (root.playerData && root.playerData.running) root.runAction(["omatube", "player", "toggle-pause"], false, "")
              }
            }

            Item {
              anchors.left: playTile.right
              anchors.leftMargin: Style.space(16)
              anchors.right: parent.right
              anchors.top: parent.top
              anchors.bottom: parent.bottom

              Column {
                id: playerTextCol
                anchors.left: parent.left
                anchors.right: statusPillsCol.left
                anchors.rightMargin: Style.space(16)
                anchors.verticalCenter: statusPillsCol.verticalCenter
                spacing: Style.space(6)

                Text {
                  textFormat: Text.PlainText
                  width: parent.width
                  text: root.playerTitle
                  color: root.foreground
                  font.family: root.fontFamily
                  font.pixelSize: Style.font.heading
                  elide: Text.ElideRight
                }

                Text {
                  textFormat: Text.PlainText
                  width: parent.width
                  visible: root.playerMetaLine.length > 0
                  text: root.playerMetaLine
                  color: root.mutedColor
                  font.family: root.fontFamily
                  font.pixelSize: Style.font.body
                  elide: Text.ElideRight
                }
              }

              // Two stacked lowercase clickable status pills
              Column {
                id: statusPillsCol
                anchors.right: parent.right
                anchors.top: parent.top
                anchors.topMargin: Style.space(2)
                spacing: Style.space(6)

                Rectangle {
                  anchors.right: parent.right
                  width: Math.max(Style.space(68), autoplayBadgeText.implicitWidth + Style.space(18))
                  height: Style.space(22)
                  radius: height / 2
                  color: autoplayPillMouse.containsMouse ? Util.alpha(root.foreground, 0.12) : root.lighterFill
                  border.width: 1
                  border.color: autoplayPillMouse.containsMouse ? Util.alpha(root.accentColor, 0.65) : Util.alpha(root.border, 0.35)

                  Text {
                    id: autoplayBadgeText
                    textFormat: Text.PlainText
                    anchors.centerIn: parent
                    text: root.autoplayPillText
                    color: autoplayPillMouse.containsMouse ? root.foreground : Util.alpha(root.foreground, 0.85)
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.caption
                  }

                  MouseArea {
                    id: autoplayPillMouse
                    anchors.fill: parent
                    hoverEnabled: true
                    cursorShape: Qt.PointingHandCursor
                    onClicked: root.runAction(["omatube", "config", "set", "autoplay", "toggle"], false, "")
                  }
                }

                Rectangle {
                  anchors.right: parent.right
                  width: Math.max(Style.space(68), audioBadgeText.implicitWidth + Style.space(18))
                  height: Style.space(22)
                  radius: height / 2
                  color: audioPillMouse.containsMouse ? Util.alpha(root.foreground, 0.12) : root.lighterFill
                  border.width: 1
                  border.color: audioPillMouse.containsMouse ? Util.alpha(root.accentColor, 0.65) : Util.alpha(root.border, 0.35)

                  Text {
                    id: audioBadgeText
                    textFormat: Text.PlainText
                    anchors.centerIn: parent
                    text: root.audioPillText
                    color: audioPillMouse.containsMouse ? root.foreground : Util.alpha(root.foreground, 0.85)
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.caption
                  }

                  MouseArea {
                    id: audioPillMouse
                    anchors.fill: parent
                    hoverEnabled: true
                    cursorShape: Qt.PointingHandCursor
                    onClicked: root.runAction(["omatube", "config", "set", "audio", "toggle"], false, "")
                  }
                }
              }

              // Progress line spanning full width from title start to right edge under pills
              Rectangle {
                id: playerProgressBar
                anchors.left: parent.left
                anchors.right: parent.right
                anchors.bottom: parent.bottom
                anchors.bottomMargin: Style.space(12)
                height: Style.space(3)
                radius: height / 2
                color: Util.alpha(root.foreground, 0.16)

                Rectangle {
                  width: parent.width * root.playerProgressRatio
                  height: parent.height
                  radius: height / 2
                  color: root.accentColor
                }
              }
            }
          }

          // 2. Static headers (Folder / History / Help / Playlist prompt)
          Row {
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.verticalCenter: parent.verticalCenter
            z: root.inInputMode ? 0 : 1
            spacing: Style.space(16)
            visible: root.mode === "playlist-prompt" || (!root.inInputMode && root.viewMode !== "queue")

            BorderSurface {
              width: Style.space(48)
              height: Style.space(48)
              anchors.verticalCenter: parent.verticalCenter
              radius: root.cornerRadius
              color: root.lighterFill
              borderSpec: Border.flat(Util.alpha(root.border, 0.25), 1)
              padding: 0

              Text {
                textFormat: Text.PlainText
                anchors.centerIn: parent
                text: {
                  if (root.mode === "playlist-prompt") return "󰐑"
                  if (root.viewMode === "history") return "󰋚"
                  if (root.viewMode === "help") return "?"
                  return "󰐑"
                }
                color: root.foreground
                font.family: root.fontFamily
                font.pixelSize: Style.font.heading + 2
              }

              MouseArea {
                anchors.fill: parent
                cursorShape: Qt.PointingHandCursor
                onClicked: if (root.mode === "console") root.goBack()
              }
            }

            Row {
              anchors.verticalCenter: parent.verticalCenter
              spacing: Style.space(10)

              Text {
                textFormat: Text.PlainText
                anchors.verticalCenter: parent.verticalCenter
                text: {
                  if (root.mode === "playlist-prompt") return strings.t("console.promptTitle")
                  if (root.viewMode === "history") return strings.t("console.history")
                  if (root.viewMode === "help") return strings.t("console.help")
                  return root.activeFolderNode
                    ? ConsoleModel.cleanText(root.activeFolderNode.title, strings.t("console.queue"))
                    : strings.t("console.queue")
                }
                color: root.foreground
                font.family: root.fontFamily
                font.pixelSize: Style.font.heading + 2
                font.bold: true
                elide: Text.ElideRight
              }

              Text {
                textFormat: Text.PlainText
                anchors.verticalCenter: parent.verticalCenter
                visible: text.length > 0
                text: {
                  if (root.mode === "playlist-prompt") return ""
                  if (root.viewMode === "history") return "· " + strings.tn("console.historyCount", root.historyVisibleCount).arg(Commons.I18n.formatNumber(root.historyVisibleCount))
                  if (root.viewMode === "help") return "· " + strings.t("console.helpSubtitle")
                  if (root.viewMode === "folder" && root.activeFolderNode) {
                    var cnt = Array.isArray(root.activeFolderNode.items) ? root.activeFolderNode.items.length : 0
                    return "· " + ConsoleModel.sourceLabel(root.activeFolderNode.source) + " · " + strings.tn("console.trackCount", cnt).arg(Commons.I18n.formatNumber(cnt))
                  }
                  return ""
                }
                color: root.mutedColor
                font.family: root.fontFamily
                font.pixelSize: Style.font.body
              }
            }
          }

          // 3. Search / Command input bar (hidden until a letter or "/" is typed)
          Rectangle {
            id: inputBar
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.verticalCenter: parent.verticalCenter
            height: Style.space(48)
            radius: root.cornerRadius
            color: root.lighterFill
            border.width: 1
            border.color: Util.alpha(root.border, root.inCommandMode ? 0.65 : 0.45)
            opacity: root.inInputMode ? 1 : 0
            z: root.inInputMode ? 2 : -1

            // Visual text + crisp caret + ghost completion suffix
            Row {
              anchors.left: parent.left
              anchors.leftMargin: Style.space(16)
              anchors.verticalCenter: parent.verticalCenter
              spacing: 0
              visible: root.inInputMode && !filterInput.preeditText

              Text {
                textFormat: Text.PlainText
                anchors.verticalCenter: parent.verticalCenter
                text: root.filterText
                color: root.foreground
                font.family: root.fontFamily
                font.pixelSize: Style.font.heading + 2
              }

              Rectangle {
                anchors.verticalCenter: parent.verticalCenter
                width: 2
                height: Style.font.heading + 6
                color: root.accentColor
              }

              Text {
                textFormat: Text.PlainText
                anchors.verticalCenter: parent.verticalCenter
                visible: root.ghostSuffix.length > 0
                text: root.ghostSuffix
                color: root.mutedColor
                font.family: root.fontFamily
                font.pixelSize: Style.font.heading + 2
              }
            }

            // Always mounted for focus + IME input capture (transparent unless preeditText is active)
            FilterInput {
              id: filterInput
              anchors.left: parent.left
              anchors.leftMargin: Style.space(16)
              anchors.right: escHintText.left
              anchors.rightMargin: Style.space(12)
              anchors.verticalCenter: parent.verticalCenter
              keyHandler: keyCatcher
              activeFocusOnPress: root.inInputMode
              selectByMouse: false
              readOnly: root.confirmOpen || root.mode !== "console"
              color: filterInput.preeditText ? root.foreground : "transparent"
              font.family: root.fontFamily
              font.pixelSize: Style.font.heading + 2
              onTextChanged: if (text !== root.filterText) root.setFilter(text)
            }

            Text {
              id: escHintText
              textFormat: Text.PlainText
              anchors.right: parent.right
              anchors.rightMargin: Style.space(16)
              anchors.verticalCenter: parent.verticalCenter
              visible: root.inInputMode
              text: root.inCommandMode ? strings.t("console.escCancels") : strings.t("console.escClears")
              color: root.mutedColor
              font.family: root.fontFamily
              font.pixelSize: Style.font.caption
            }
          }

          // Divider line under top area
          Rectangle {
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.bottom: parent.bottom
            height: 1
            color: Util.alpha(root.border, 0.25)
          }
        }

        // Main content area (ListView OR Help screen)
        Item {
          width: parent.width
          height: parent.height - root.topAreaHeight - root.footerHeight - root.contentSpacing * 2
          clip: true

          // Help screen (centred single-column stack with keycaps)
          Flickable {
            id: helpFlick
            anchors.fill: parent
            visible: root.mode === "console" && root.viewMode === "help" && !root.inInputMode
            contentWidth: width
            contentHeight: helpCol.implicitHeight + Style.space(16)
            clip: true
            boundsBehavior: Flickable.StopAtBounds

            WheelHandler {
              acceptedDevices: PointerDevice.Mouse | PointerDevice.TouchPad
              target: null
              onWheel: function(event) { Util.wheelScroll(helpFlick, event, Style.space(60)) }
            }

            Column {
              id: helpCol
              width: Math.min(parent.width, Style.space(780))
              anchors.horizontalCenter: parent.horizontalCenter
              topPadding: Style.space(8)
              spacing: Style.space(18)

              Repeater {
                model: ConsoleModel.HELP_SECTIONS

                Column {
                  required property var modelData
                  width: helpCol.width
                  spacing: Style.space(6)

                  Text {
                    textFormat: Text.PlainText
                    text: modelData.title
                    color: root.mutedColor
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.caption
                    font.bold: true
                  }

                  Rectangle {
                    width: parent.width
                    height: 1
                    color: Util.alpha(root.border, 0.2)
                  }

                  Column {
                    width: parent.width
                    spacing: Style.space(6)
                    topPadding: Style.space(2)

                    Repeater {
                      model: modelData.rows

                      Item {
                        id: helpRowItem
                        required property var modelData
                        width: parent.width
                        height: Math.max(Style.space(28), descText.implicitHeight + Style.space(4))

                        Row {
                          id: capsRow
                          anchors.left: parent.left
                          anchors.verticalCenter: parent.verticalCenter
                          width: Style.space(210)
                          spacing: Style.space(4)

                          Repeater {
                            model: helpRowItem.modelData.caps

                            Row {
                              required property int index
                              required property string modelData
                              anchors.verticalCenter: parent.verticalCenter
                              spacing: Style.space(4)

                              Text {
                                textFormat: Text.PlainText
                                visible: index > 0 && helpRowItem.modelData.sep.trim().length > 0
                                anchors.verticalCenter: parent.verticalCenter
                                text: helpRowItem.modelData.sep.trim()
                                color: root.mutedColor
                                font.family: root.fontFamily
                                font.pixelSize: Style.font.caption
                              }

                              Rectangle {
                                anchors.verticalCenter: parent.verticalCenter
                                width: capText.implicitWidth + Style.space(12)
                                height: Style.space(22)
                                radius: Style.space(4)
                                color: root.lighterFill
                                border.width: 1
                                border.color: Util.alpha(root.border, 0.45)

                                Text {
                                  id: capText
                                  textFormat: Text.PlainText
                                  anchors.centerIn: parent
                                  text: modelData
                                  color: root.foreground
                                  font.family: root.fontFamily
                                  font.pixelSize: Style.font.caption
                                }
                              }
                            }
                          }
                        }

                        Text {
                          id: descText
                          textFormat: Text.PlainText
                          anchors.left: capsRow.right
                          anchors.leftMargin: Style.space(12)
                          anchors.right: parent.right
                          anchors.verticalCenter: parent.verticalCenter
                          text: modelData.desc
                          color: Util.alpha(root.foreground, 0.9)
                          font.family: root.fontFamily
                          font.pixelSize: Style.font.body
                          wrapMode: Text.WordWrap
                        }

                        MouseArea {
                          anchors.fill: parent
                          visible: !!modelData.cmd
                          cursorShape: Qt.PointingHandCursor
                          onClicked: root.executeParsedCommand({ cmd: modelData.cmd, arg: "", raw: modelData.cmd })
                        }
                      }
                    }
                  }
                }
              }
            }
          }

          // Queue / Folder / History / Search / Commands / Prompt ListView
          ListView {
            id: resultList
            anchors.fill: parent
            visible: !(root.mode === "console" && root.viewMode === "help" && !root.inInputMode)
            model: displayModel
            clip: true
            spacing: Style.space(4)
            boundsBehavior: Flickable.StopAtBounds

            WheelHandler {
              acceptedDevices: PointerDevice.Mouse | PointerDevice.TouchPad
              target: null
              onWheel: function(event) { Util.wheelScroll(resultList, event, root.rowHeight * 3) }
            }

            delegate: Item {
              id: rowWrap
              required property int index
              required property string rowKind
              required property string glyph
              required property string label
              required property string subtext
              required property string clockTime
              required property bool active
              required property string nodeId
              required property string trackId
              required property double progress

              readonly property bool isSection: rowKind === "section"
              readonly property bool hasCursor: !isSection && root.cursorActive && index === root.selectedIndex
              readonly property bool hasGlyph: !isSection && glyph.length > 0
              readonly property bool deletable: rowKind === "video" || rowKind === "playlist" || rowKind === "track" || rowKind === "history"
              readonly property double effectiveProgress: {
                if (rowKind === "playlist" || rowKind === "section" || rowKind === "command" || rowKind === "prompt") return 0
                if (active && root.playerDuration > 0 && root.playerProgressRatio > 0) return root.playerProgressRatio
                var p = Number(progress) || 0
                return Math.max(0, Math.min(1, p))
              }
              readonly property bool showProgressBar: effectiveProgress > 0

              width: ListView.view.width
              height: isSection ? Style.space(30) : root.rowHeight

              // Non-selectable History date heading
              Text {
                textFormat: Text.PlainText
                visible: rowWrap.isSection
                anchors.left: parent.left
                anchors.leftMargin: Style.space(12)
                anchors.bottom: parent.bottom
                anchors.bottomMargin: Style.space(4)
                text: rowWrap.label
                color: root.mutedColor
                font.family: root.fontFamily
                font.pixelSize: Style.font.caption
                font.bold: true
              }

              // Interactive row background
              Rectangle {
                visible: !rowWrap.isSection
                anchors.fill: parent
                radius: root.cornerRadius
                color: rowWrap.hasCursor ? root.selectedBackground : (rowHover.hovered ? root.lighterFill : "transparent")

                HoverHandler { id: rowHover }

                Text {
                  id: glyphText
                  textFormat: Text.PlainText
                  visible: rowWrap.hasGlyph
                  anchors.left: parent.left
                  anchors.leftMargin: Style.space(14)
                  anchors.verticalCenter: parent.verticalCenter
                  width: Style.space(22)
                  horizontalAlignment: Text.AlignHCenter
                  text: rowWrap.glyph
                  color: rowWrap.hasCursor ? root.selectedText : (rowWrap.active ? root.accentColor : Util.alpha(root.mutedColor, 0.95))
                  font.family: root.fontFamily
                  font.pixelSize: Style.font.title
                }

                Column {
                  anchors.left: rowWrap.hasGlyph ? glyphText.right : parent.left
                  anchors.leftMargin: rowWrap.hasGlyph ? Style.space(12) : Style.space(16)
                  anchors.right: rightMetaRow.left
                  anchors.rightMargin: Style.space(12)
                  anchors.verticalCenter: parent.verticalCenter
                  spacing: Style.space(2)

                  Text {
                    textFormat: Text.PlainText
                    width: parent.width
                    text: rowWrap.label
                    color: rowWrap.hasCursor ? root.selectedText : root.foreground
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.heading
                    font.bold: rowWrap.active
                    elide: Text.ElideRight
                  }

                  Text {
                    textFormat: Text.PlainText
                    width: parent.width
                    visible: rowWrap.subtext.length > 0
                    text: rowWrap.subtext
                    color: rowWrap.hasCursor ? Util.alpha(root.selectedText, 0.85) : root.mutedColor
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.body
                    elide: Text.ElideRight
                  }

                  Item {
                    visible: rowWrap.showProgressBar
                    width: parent.width
                    height: Style.space(8)

                    Rectangle {
                      anchors.left: parent.left
                      anchors.right: parent.right
                      anchors.bottom: parent.bottom
                      height: Style.space(3)
                      radius: height / 2
                      color: rowWrap.hasCursor ? Util.alpha(root.selectedText, 0.22) : Util.alpha(root.foreground, 0.14)

                      Rectangle {
                        width: parent.width * rowWrap.effectiveProgress
                        height: parent.height
                        radius: height / 2
                        color: rowWrap.hasCursor ? root.selectedText : root.accentColor
                      }
                    }
                  }
                }

                Row {
                  id: rightMetaRow
                  anchors.right: parent.right
                  anchors.rightMargin: Style.space(12)
                  anchors.verticalCenter: parent.verticalCenter
                  spacing: Style.space(10)

                  Text {
                    textFormat: Text.PlainText
                    visible: rowWrap.clockTime.length > 0
                    anchors.verticalCenter: parent.verticalCenter
                    text: rowWrap.clockTime
                    color: rowWrap.hasCursor ? Util.alpha(root.selectedText, 0.85) : root.mutedColor
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.caption
                  }

                  PanelActionButton {
                    visible: rowWrap.deletable && (rowWrap.hasCursor || rowHover.hovered) && !root.confirmOpen
                    anchors.verticalCenter: parent.verticalCenter
                    iconText: "✕"
                    tooltipText: strings.t("console.removeTooltip")
                    foreground: Util.alpha(rowWrap.hasCursor ? root.selectedText : root.foreground, 0.72)
                    hoverColor: root.urgentColor
                    fontFamily: root.fontFamily
                    fontSize: Style.font.body
                    onClicked: root.removeIndex(rowWrap.index)
                  }
                }

                MouseArea {
                  anchors.fill: parent
                  anchors.rightMargin: rowWrap.deletable ? Style.space(42) : 0
                  hoverEnabled: true
                  cursorShape: Qt.PointingHandCursor
                  onEntered: {
                    root.cursorActive = true
                    root.selectedIndex = rowWrap.index
                  }
                  onClicked: function(mouse) {
                    root.cursorActive = true
                    root.selectedIndex = rowWrap.index
                    var playDirect = (mouse.modifiers & Qt.ShiftModifier) !== 0
                    root.activateIndex(rowWrap.index, playDirect)
                  }
                }
              }
            }
          }

          Text {
            textFormat: Text.PlainText
            anchors.centerIn: parent
            width: parent.width - Style.space(32)
            horizontalAlignment: Text.AlignHCenter
            wrapMode: Text.WordWrap
            visible: !(root.mode === "console" && root.viewMode === "help" && !root.inInputMode) && displayModel.count === 0
            text: {
              if (root.inCommandMode) return strings.t("console.emptyCommand").arg(root.filterText)
              if (root.stateLoading && !root.stateReady) return strings.t("console.loading")
              if (root.inInputMode && !root.inCommandMode) return strings.t("console.emptySearch").arg(root.filterText)
              if (root.viewMode === "history") return strings.t("console.emptyHistory")
              if (root.viewMode === "folder") return strings.t("console.emptyFolder")
              return strings.t("console.emptyQueue")
            }
            color: root.mutedColor
            font.family: root.fontFamily
            font.pixelSize: Style.font.body
          }
        }

        // Centred footer key legend (or transient status notice)
        Item {
          width: parent.width
          height: root.footerHeight

          Text {
            textFormat: Text.PlainText
            anchors.centerIn: parent
            visible: root.statusNotice.length > 0
            text: root.statusNotice
            color: root.accentColor
            font.family: root.fontFamily
            font.pixelSize: Style.font.body
            elide: Text.ElideRight
          }

          Column {
            anchors.centerIn: parent
            visible: root.statusNotice.length === 0
            spacing: Style.space(3)

            Repeater {
              model: root.footerLines

              Row {
                required property var modelData
                anchors.horizontalCenter: parent.horizontalCenter
                spacing: Style.space(8)

                Repeater {
                  model: modelData

                  Row {
                    required property int index
                    required property var modelData
                    spacing: Style.space(5)

                    Text {
                      textFormat: Text.PlainText
                      visible: index > 0
                      text: "·"
                      color: Util.alpha(root.mutedColor, 0.7)
                      font.family: root.fontFamily
                      font.pixelSize: Style.font.body
                    }

                    Text {
                      textFormat: Text.PlainText
                      text: modelData.k
                      color: root.foreground
                      font.family: root.fontFamily
                      font.pixelSize: Style.font.body
                    }

                    Text {
                      textFormat: Text.PlainText
                      text: modelData.d
                      color: root.mutedColor
                      font.family: root.fontFamily
                      font.pixelSize: Style.font.body
                    }
                  }
                }
              }
            }
          }
        }
      }

      // Custom confirmation dialog overlay (07-confirm-remove-playlist.png)
      Rectangle {
        anchors.fill: parent
        z: 25
        visible: root.confirmOpen
        radius: root.cornerRadius
        color: Util.alpha(root.background, 0.72)

        MouseArea {
          anchors.fill: parent
          onClicked: {
            root.confirmOpen = false
            Qt.callLater(function() { filterInput.forceActiveFocus() })
          }
        }

        BorderSurface {
          id: confirmCard
          width: Math.min(parent.width - Style.space(48), Style.space(450))
          height: confirmCol.implicitHeight + Style.space(44)
          anchors.centerIn: parent
          radius: root.cornerRadius + 2
          color: root.background
          borderSpec: Border.flat(Util.alpha(root.border, 0.7), 1)
          padding: Style.space(22)

          MouseArea { anchors.fill: parent; onClicked: {} }

          Column {
            id: confirmCol
            anchors.fill: parent
            anchors.topMargin: confirmCard.contentTopInset
            anchors.rightMargin: confirmCard.contentRightInset
            anchors.bottomMargin: confirmCard.contentBottomInset
            anchors.leftMargin: confirmCard.contentLeftInset
            spacing: Style.space(12)

            Row {
              width: parent.width
              spacing: Style.space(8)

              Text {
                textFormat: Text.PlainText
                anchors.verticalCenter: parent.verticalCenter
                text: "⚠"
                color: root.urgentColor
                font.family: root.fontFamily
                font.pixelSize: Style.font.heading
              }

              Text {
                textFormat: Text.PlainText
                anchors.verticalCenter: parent.verticalCenter
                text: root.confirmTitle
                color: root.foreground
                font.family: root.fontFamily
                font.pixelSize: Style.font.heading
                font.bold: true
                elide: Text.ElideRight
              }
            }

            Text {
              textFormat: Text.PlainText
              width: parent.width
              text: root.confirmMessage
              color: root.foreground
              font.family: root.fontFamily
              font.pixelSize: Style.font.body + 1
              wrapMode: Text.WordWrap
            }

            Text {
              textFormat: Text.PlainText
              width: parent.width
              visible: root.confirmNote.length > 0
              text: root.confirmNote
              color: root.mutedColor
              font.family: root.fontFamily
              font.pixelSize: Style.font.caption + 1
              wrapMode: Text.WordWrap
            }

            Row {
              anchors.right: parent.right
              topPadding: Style.space(8)
              spacing: Style.space(12)

              // Cancel button (index 0)
              Rectangle {
                readonly property bool focused: root.confirmSelectedIndex === 0
                width: cancelRow.implicitWidth + Style.space(32)
                height: Style.space(38)
                radius: root.cornerRadius
                color: focused ? Util.alpha(root.foreground, 0.08) : "transparent"
                border.width: focused ? 2 : 1
                border.color: focused ? root.accentColor : Util.alpha(root.border, 0.45)

                Row {
                  id: cancelRow
                  anchors.centerIn: parent
                  spacing: Style.space(8)

                  Text {
                    textFormat: Text.PlainText
                    anchors.verticalCenter: parent.verticalCenter
                    text: strings.t("console.cancelAction")
                    color: root.foreground
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.body
                  }

                  Rectangle {
                    visible: parent.parent.focused
                    anchors.verticalCenter: parent.verticalCenter
                    width: cancelHintText.implicitWidth + Style.space(10)
                    height: Style.space(19)
                    radius: Style.space(4)
                    color: root.lighterFill
                    border.width: 1
                    border.color: Util.alpha(root.border, 0.5)

                    Text {
                      id: cancelHintText
                      textFormat: Text.PlainText
                      anchors.centerIn: parent
                      text: strings.t("console.enterHint")
                      color: root.mutedColor
                      font.family: root.fontFamily
                      font.pixelSize: Style.font.caption - 1
                    }
                  }
                }

                MouseArea {
                  anchors.fill: parent
                  hoverEnabled: true
                  cursorShape: Qt.PointingHandCursor
                  onEntered: root.confirmSelectedIndex = 0
                  onClicked: {
                    root.confirmOpen = false
                    Qt.callLater(function() { filterInput.forceActiveFocus() })
                  }
                }
              }

              // Destructive Remove/Clear button (index 1, default focus)
              Rectangle {
                readonly property bool focused: root.confirmSelectedIndex === 1
                width: removeRow.implicitWidth + Style.space(32)
                height: Style.space(38)
                radius: root.cornerRadius
                color: focused ? Util.alpha(root.urgentColor, 0.24) : Util.alpha(root.urgentColor, 0.12)
                border.width: focused ? 2 : 1
                border.color: focused ? root.accentColor : Util.alpha(root.urgentColor, 0.55)

                Row {
                  id: removeRow
                  anchors.centerIn: parent
                  spacing: Style.space(8)

                  Text {
                    textFormat: Text.PlainText
                    anchors.verticalCenter: parent.verticalCenter
                    text: "✕ " + root.confirmButtonText
                    color: root.urgentColor
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.body
                    font.bold: true
                  }

                  Rectangle {
                    visible: parent.parent.focused
                    anchors.verticalCenter: parent.verticalCenter
                    width: removeHintText.implicitWidth + Style.space(10)
                    height: Style.space(19)
                    radius: Style.space(4)
                    color: root.lighterFill
                    border.width: 1
                    border.color: Util.alpha(root.border, 0.5)

                    Text {
                      id: removeHintText
                      textFormat: Text.PlainText
                      anchors.centerIn: parent
                      text: strings.t("console.enterHint")
                      color: root.mutedColor
                      font.family: root.fontFamily
                      font.pixelSize: Style.font.caption - 1
                    }
                  }
                }

                MouseArea {
                  anchors.fill: parent
                  hoverEnabled: true
                  cursorShape: Qt.PointingHandCursor
                  onEntered: root.confirmSelectedIndex = 1
                  onClicked: root.confirmDialogAccepted()
                }
              }
            }
          }
        }
      }
    }
  }
}

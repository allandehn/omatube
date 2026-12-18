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
  property int selectedIndex: 0
  property bool cursorActive: true

  property var queueData: ({ version: 1, active_node_id: "", active_track_id: "", nodes: [] })
  property var historyData: []
  property var playerData: ({ running: false })
  property var configData: ({ autoplay: true, single_instance: true, audio: "default" })
  property bool stateLoading: false
  property bool stateReady: false

  property string promptUrl: ""
  property string promptSelectionFile: ""
  property string promptDoneFile: ""
  property bool promptResolved: false

  property bool confirmOpen: false
  property string confirmMessage: ""
  property string confirmButtonText: ""
  property string confirmKind: ""      // "delete-folder" | "clear-queue" | "clear-history"
  property string confirmNodeId: ""
  property string confirmAge: ""

  property string statusNotice: ""

  Commons.Translations { id: strings; directory: Qt.resolvedUrl("i18n") }

  property color background: Commons.Color.menu.background
  property color foreground: Commons.Color.menu.text
  property color border: Commons.Color.menu.border
  property var borderSpec: Border.surfaceSpec("menu", "border", border, Math.max(1, Style.space(2)))
  property color scrim: Commons.Color.menu.scrim
  property color selectedBackground: Commons.Color.menu.selectedBackground
  property color selectedText: Commons.Color.menu.selectedText
  readonly property int cornerRadius: Style.cornerRadius
  property string fontFamily: Style.font.menuFamily
  property int contentMargin: Style.spacing.panelPadding
  property int headerHeight: Math.max(Style.space(32), Style.font.title + Style.spacing.sm)
  property int searchHeight: Math.max(Style.space(38), Style.font.heading + Style.spacing.controlPaddingY * 2)
  property int footerHeight: Math.max(Style.space(24), Style.font.caption + Style.spacing.sm)
  property int contentSpacing: Style.spacing.sm
  property int cardWidth: root.mode === "playlist-prompt"
    ? Math.min(Style.space(620), panel.width - Style.gapsOut * 2)
    : Math.min(Style.space(820), panel.width - Style.gapsOut * 2)
  property int rowHeight: Math.max(Style.space(52), Style.font.body + Style.font.caption + Style.spacing.rowPaddingX * 2)
  property int cardHeight: root.mode === "playlist-prompt"
    ? Math.min(
        contentMargin * 2 + Style.space(8) + headerHeight + contentSpacing * 2 + rowHeight * 2 + Style.space(8) + footerHeight,
        panel.height - Style.gapsOut * 2
      )
    : Math.min(Style.space(620), panel.height - Style.gapsOut * 2)

  readonly property var activeFolderNode: ConsoleModel.findNode(root.queueData, root.openNodeId)
  readonly property bool inCommandMode: root.mode === "console" && ConsoleModel.isCommandInput(root.filterText)

  readonly property string breadcrumbText: {
    if (root.mode === "playlist-prompt") return strings.t("console.promptTitle")
    if (root.viewMode === "history") return strings.t("console.queue") + " / " + strings.t("console.history")
    if (root.viewMode === "help") return strings.t("console.queue") + " / " + strings.t("console.help")
    if (root.viewMode === "folder") {
      var fname = root.activeFolderNode
        ? ConsoleModel.cleanText(root.activeFolderNode.title, strings.t("console.queue"))
        : strings.t("console.queue")
      return strings.t("console.queue") + " / " + fname
    }
    return strings.t("console.queue")
  }

  readonly property string playerBadgeText: {
    if (!root.playerData || !root.playerData.running) return ""
    var t = ConsoleModel.cleanText(root.playerData["media-title"] || root.playerData.path || "", "")
    if (!t) return ""
    var glyph = root.playerData.pause ? "⏸ " : "▶ "
    return glyph + t
  }

  readonly property string footerText: {
    if (root.statusNotice) return root.statusNotice
    if (root.mode === "playlist-prompt") return strings.t("console.footerPrompt")
    if (root.viewMode === "history") return strings.t("console.footerHistory")
    if (root.viewMode === "help") return strings.t("console.footerHelp")
    if (root.viewMode === "folder") return strings.t("console.footerFolder")
    return strings.t("console.footerQueue")
  }

  ListModel { id: displayModel }

  Timer {
    id: statusTimer
    interval: 3000
    repeat: false
    onTriggered: root.statusNotice = ""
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
      root.opened = true
      root.rebuildDisplay()
      Qt.callLater(function() { keyCatcher.forceActiveFocus() })
      return
    }

    root.openNodeId = ""
    root.viewMode = payload.view === "history" ? "history" : "queue"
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
    root.selectedIndex = 0
    root.cursorActive = true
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
      rows = ConsoleModel.buildHelpRows(root.filterText)
    } else if (root.viewMode === "history") {
      rows = ConsoleModel.buildHistoryRows(root.historyData, root.filterText, null, {
        watched: strings.t("console.watched")
      })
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
          root.filterText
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

    displayModel.clear()
    for (var i = 0; i < rows.length; i++) {
      displayModel.append(rows[i])
    }
    if (displayModel.count === 0) {
      root.selectedIndex = -1
    } else if (root.selectedIndex < 0 || root.selectedIndex >= displayModel.count) {
      root.selectedIndex = 0
    }
    if (displayModel.count > 0 && root.selectedIndex >= 0) {
      resultList.positionViewAtIndex(root.selectedIndex, ListView.Contain)
    }
  }

  function select(delta) {
    if (displayModel.count === 0) return
    root.cursorActive = true
    var next = root.selectedIndex + delta
    if (next < 0) next = 0
    if (next >= displayModel.count) next = displayModel.count - 1
    root.selectedIndex = next
    resultList.positionViewAtIndex(next, ListView.Contain)
  }

  function selectAbsolute(index) {
    if (displayModel.count === 0) return
    root.cursorActive = true
    var next = Math.max(0, Math.min(displayModel.count - 1, index))
    root.selectedIndex = next
    resultList.positionViewAtIndex(next, ListView.Contain)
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
      root.selectedIndex = 0
      root.rebuildDisplay()
      return
    }
    root.close()
  }

  function enterFolder(nodeId) {
    root.openNodeId = String(nodeId || "")
    root.viewMode = "folder"
    root.setFilter("")
  }

  function executeParsedCommand(parsed) {
    if (!parsed) return
    switch (parsed.cmd) {
      case "/help":
        root.viewMode = "help"
        root.setFilter("")
        return
      case "/queue":
        root.openNodeId = ""
        root.viewMode = "queue"
        root.setFilter("")
        root.refreshState()
        return
      case "/history":
        root.openNodeId = ""
        root.viewMode = "history"
        root.setFilter("")
        root.refreshState()
        return
      case "/history clear":
        root.confirmKind = "clear-history"
        root.confirmAge = parsed.arg
        root.confirmButtonText = strings.t("console.clearAction")
        root.confirmMessage = parsed.arg
          ? strings.t("console.confirmClearHistoryAge").arg(parsed.arg)
          : strings.t("console.confirmClearHistory")
        root.confirmOpen = true
        return
      case "/autoplay":
        var arg = parsed.arg.toLowerCase()
        if (arg !== "on" && arg !== "off") arg = "toggle"
        root.setFilter("")
        root.runAction(["omatube", "config", "set", "autoplay", arg], false, "")
        return
      case "/mono":
        root.setFilter("")
        root.runAction(["omatube", "player", "audio", "mono"], false, "Audio: mono")
        return
      case "/stereo":
        root.setFilter("")
        root.runAction(["omatube", "player", "audio", "stereo"], false, "Audio: stereo")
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
        root.confirmKind = "clear-queue"
        root.confirmButtonText = strings.t("console.clearAction")
        root.confirmMessage = strings.t("console.confirmClearQueue")
        root.confirmOpen = true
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
      // If user typed a partial command like "/mon" and there's a single/highlighted match, run that command.
      var row = (index >= 0 && index < displayModel.count) ? displayModel.get(index) : null
      var exact = false
      for (var i = 0; i < ConsoleModel.COMMANDS.length; i++) {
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
    if (!item) return

    if (item.rowKind === "help") {
      if (item.completion) root.executeParsedCommand({ cmd: item.completion, arg: "", raw: item.completion })
      return
    }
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
    if (!item) return

    if (item.rowKind === "playlist") {
      root.confirmKind = "delete-folder"
      root.confirmNodeId = item.nodeId
      root.confirmButtonText = strings.t("console.deleteAction")
      var countText = strings.tn("console.trackCount", item.itemCount).arg(Commons.I18n.formatNumber(item.itemCount))
      root.confirmMessage = strings.t("console.confirmDeleteFolder").arg(item.label).arg(countText)
      root.confirmOpen = true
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
            root.stateReady = true
            root.rebuildDisplay()
          }
        } catch (e) {}
      }
    }
    onExited: function(exitCode) {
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
        z: root.confirmOpen ? 20 : 0
        focus: true

        Keys.priority: Keys.BeforeItem
        Keys.onPressed: function(event) {
          if (root.confirmOpen) {
            if (confirmDialog.handleKey(event)) event.accepted = true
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
          } else if (Util.editsFilter(event, root.filterText)) {
            root.setFilter(Util.editedFilter(event, root.filterText))
            event.accepted = true
          } else if (event.key === Qt.Key_Backspace && !root.filterText) {
            root.goBack()
            event.accepted = true
          } else if (event.key === Qt.Key_Tab && root.inCommandMode) {
            root.autocompleteSelectedCommand()
            event.accepted = true
          } else if (navKey === Qt.Key_Left && !root.inCommandMode) {
            if (root.viewMode !== "queue") root.goBack()
            event.accepted = true
          } else if (navKey === Qt.Key_Right && !root.inCommandMode) {
            if (root.selectedIndex >= 0 && root.selectedIndex < displayModel.count) {
              var sel = displayModel.get(root.selectedIndex)
              if (sel && sel.rowKind === "playlist") root.enterFolder(sel.nodeId)
            }
            event.accepted = true
          } else if (event.key === Qt.Key_Delete) {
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
            root.selectAbsolute(0)
            event.accepted = true
          } else if (event.key === Qt.Key_End) {
            root.selectAbsolute(displayModel.count - 1)
            event.accepted = true
          } else if (event.key === Qt.Key_Return || event.key === Qt.Key_Enter) {
            var shiftHeld = (event.modifiers & Qt.ShiftModifier) !== 0
            root.activateIndex(root.selectedIndex, shiftHeld)
            event.accepted = true
          }
        }

        ConfirmDialog {
          id: confirmDialog

          anchors.fill: parent
          opened: root.confirmOpen
          z: 10
          message: root.confirmMessage
          confirmText: root.confirmButtonText
          background: root.background
          foreground: root.foreground
          scrim: root.scrim
          selectedBackground: root.selectedBackground
          selectedText: root.selectedText
          fontFamily: root.fontFamily
          cornerRadius: root.cornerRadius
          onCanceled: {
            root.confirmOpen = false
            Qt.callLater(function() { filterInput.forceActiveFocus() })
          }
          onConfirmed: root.confirmDialogAccepted()
        }
      }

      Column {
        anchors.fill: parent
        anchors.topMargin: card.contentTopInset
        anchors.rightMargin: card.contentRightInset
        anchors.bottomMargin: card.contentBottomInset
        anchors.leftMargin: card.contentLeftInset
        spacing: root.contentSpacing

        // Breadcrumb + live playback / autoplay header
        Item {
          width: parent.width
          height: root.headerHeight

          Row {
            id: headerLeft
            anchors.left: parent.left
            anchors.verticalCenter: parent.verticalCenter
            spacing: Style.spacing.sm

            PanelActionButton {
              id: backButton
              visible: root.mode === "console" && root.viewMode !== "queue"
              anchors.verticalCenter: parent.verticalCenter
              iconText: Commons.I18n.rightToLeft ? "→" : "←"
              tooltipText: strings.t("console.backTooltip")
              foreground: Util.alpha(root.foreground, 0.7)
              hoverColor: root.selectedText
              fontFamily: root.fontFamily
              fontSize: Style.font.title
              onClicked: root.goBack()
            }

            Text {
              textFormat: Text.PlainText
              anchors.verticalCenter: parent.verticalCenter
              text: root.breadcrumbText
              color: root.foreground
              font.family: root.fontFamily
              font.pixelSize: Style.font.title
              font.bold: true
              width: Math.min(implicitWidth, root.cardWidth * 0.52)
              elide: Text.ElideRight
            }
          }

          Row {
            anchors.right: parent.right
            anchors.verticalCenter: parent.verticalCenter
            spacing: Style.spacing.sm
            visible: root.mode === "console"

            Text {
              textFormat: Text.PlainText
              visible: root.playerBadgeText.length > 0
              anchors.verticalCenter: parent.verticalCenter
              text: root.playerBadgeText
              color: root.selectedText
              font.family: root.fontFamily
              font.pixelSize: Style.font.caption
              width: Math.min(implicitWidth, Style.space(260))
              elide: Text.ElideRight
            }

            BorderSurface {
              anchors.verticalCenter: parent.verticalCenter
              height: Style.space(24)
              width: autoplayPillText.implicitWidth + Style.space(14)
              radius: root.cornerRadius
              color: Util.alpha(root.foreground, 0.06)
              borderSpec: Border.flat(Util.alpha(root.border, 0.35), Style.normalBorderWidth)
              padding: 0

              Text {
                id: autoplayPillText
                textFormat: Text.PlainText
                anchors.centerIn: parent
                text: (root.configData && root.configData.autoplay === false)
                  ? strings.t("console.autoplayOff")
                  : strings.t("console.autoplayOn")
                color: Util.alpha(root.foreground, 0.85)
                font.family: root.fontFamily
                font.pixelSize: Style.font.caption
              }

              MouseArea {
                anchors.fill: parent
                cursorShape: Qt.PointingHandCursor
                onClicked: root.runAction(["omatube", "config", "set", "autoplay", "toggle"], false, "")
              }
            }

            PanelActionButton {
              anchors.verticalCenter: parent.verticalCenter
              iconText: "󰋚"
              tooltipText: strings.t("console.historyTooltip")
              foreground: root.viewMode === "history" ? root.selectedText : Util.alpha(root.foreground, 0.6)
              hoverColor: root.selectedText
              fontFamily: root.fontFamily
              fontSize: Style.font.title
              onClicked: {
                root.openNodeId = ""
                root.viewMode = root.viewMode === "history" ? "queue" : "history"
                root.setFilter("")
              }
            }
          }
        }

        // Search / command bar (hidden in 1-keypress playlist prompt mode)
        BorderSurface {
          id: searchBox
          visible: root.mode === "console"
          width: parent.width
          height: root.searchHeight
          radius: root.cornerRadius
          color: Util.alpha(root.foreground, 0.05)
          borderSpec: Border.flat(root.inCommandMode ? root.selectedText : Util.alpha(root.border, 0.32), Style.normalBorderWidth)
          padding: Style.space(10)

          FilterInput {
            id: filterInput
            anchors.left: parent.left
            anchors.leftMargin: Style.space(10)
            anchors.right: parent.right
            anchors.rightMargin: Style.space(10)
            anchors.verticalCenter: parent.verticalCenter
            keyHandler: keyCatcher
            readOnly: root.confirmOpen || root.mode !== "console"
            color: root.foreground
            font.family: root.fontFamily
            font.pixelSize: Style.font.heading
            onTextChanged: if (text !== root.filterText) root.setFilter(text)
          }

          Text {
            textFormat: Text.PlainText
            anchors.fill: filterInput
            verticalAlignment: Text.AlignVCenter
            visible: !root.filterText && !filterInput.preeditText
            text: strings.t("console.searchPlaceholder")
            color: root.foreground
            opacity: 0.55
            font.family: root.fontFamily
            font.pixelSize: Style.font.heading
            elide: Text.ElideRight
          }
        }

        // Main rows list
        Item {
          width: parent.width
          height: parent.height - root.headerHeight - (searchBox.visible ? root.searchHeight + root.contentSpacing : 0) - root.footerHeight - root.contentSpacing * 2
          clip: true

          ListView {
            id: resultList
            anchors.fill: parent
            model: displayModel
            clip: true
            spacing: Style.space(4)
            boundsBehavior: Flickable.StopAtBounds

            WheelHandler {
              acceptedDevices: PointerDevice.Mouse | PointerDevice.TouchPad
              target: null
              onWheel: function(event) { Util.wheelScroll(resultList, event, root.rowHeight * 3) }
            }

            delegate: Rectangle {
              id: row
              required property int index
              required property string rowKind
              required property string glyph
              required property string label
              required property string subtext
              required property bool active
              required property string nodeId
              required property string trackId

              readonly property bool hasCursor: root.cursorActive && index === root.selectedIndex
              readonly property bool deletable: rowKind === "video" || rowKind === "playlist" || rowKind === "track" || rowKind === "history"

              width: ListView.view.width
              height: root.rowHeight
              radius: root.cornerRadius
              color: hasCursor ? root.selectedBackground : "transparent"

              HoverHandler { id: rowHover }

              Text {
                id: glyphText
                textFormat: Text.PlainText
                anchors.left: parent.left
                anchors.leftMargin: Style.space(12)
                anchors.verticalCenter: parent.verticalCenter
                width: Style.space(22)
                horizontalAlignment: Text.AlignHCenter
                text: row.glyph
                color: row.active ? root.selectedText : (row.hasCursor ? root.selectedText : Util.alpha(root.foreground, 0.8))
                font.family: root.fontFamily
                font.pixelSize: Style.font.title
              }

              Column {
                anchors.left: glyphText.right
                anchors.leftMargin: Style.space(10)
                anchors.right: deleteBtn.visible ? deleteBtn.left : (chevronText.visible ? chevronText.left : parent.right)
                anchors.rightMargin: Style.space(10)
                anchors.verticalCenter: parent.verticalCenter
                spacing: Style.space(2)

                Text {
                  textFormat: Text.PlainText
                  width: parent.width
                  text: row.label
                  color: row.hasCursor ? root.selectedText : root.foreground
                  font.family: root.fontFamily
                  font.pixelSize: Style.font.title
                  font.bold: row.active
                  elide: Text.ElideRight
                }

                Text {
                  textFormat: Text.PlainText
                  width: parent.width
                  visible: row.subtext.length > 0
                  text: row.subtext
                  color: row.hasCursor ? Util.alpha(root.selectedText, 0.82) : Util.alpha(root.foreground, 0.65)
                  font.family: root.fontFamily
                  font.pixelSize: Style.font.caption
                  elide: Text.ElideRight
                }
              }

              Text {
                id: chevronText
                textFormat: Text.PlainText
                visible: row.rowKind === "playlist" && !(deleteBtn.visible)
                anchors.right: parent.right
                anchors.rightMargin: Style.space(12)
                anchors.verticalCenter: parent.verticalCenter
                text: Commons.I18n.rightToLeft ? "‹" : "›"
                color: row.hasCursor ? root.selectedText : Util.alpha(root.foreground, 0.5)
                font.family: root.fontFamily
                font.pixelSize: Style.font.heading
              }

              MouseArea {
                anchors.fill: parent
                hoverEnabled: true
                cursorShape: Qt.PointingHandCursor
                onEntered: {
                  root.cursorActive = true
                  root.selectedIndex = row.index
                }
                onClicked: function(mouse) {
                  root.cursorActive = true
                  root.selectedIndex = row.index
                  var playDirect = (mouse.modifiers & Qt.ShiftModifier) !== 0
                  root.activateIndex(row.index, playDirect)
                }
              }

              PanelActionButton {
                id: deleteBtn
                visible: row.deletable && (row.hasCursor || rowHover.hovered) && !root.confirmOpen
                anchors.right: parent.right
                anchors.rightMargin: Style.space(8)
                anchors.verticalCenter: parent.verticalCenter
                iconText: "✕"
                tooltipText: strings.t("console.removeTooltip")
                foreground: Util.alpha(row.hasCursor ? root.selectedText : root.foreground, 0.65)
                hoverColor: Commons.Color.urgent
                fontFamily: root.fontFamily
                fontSize: Style.font.body
                onClicked: root.removeIndex(row.index)
              }
            }
          }

          Text {
            textFormat: Text.PlainText
            anchors.centerIn: parent
            width: parent.width - Style.space(32)
            horizontalAlignment: Text.AlignHCenter
            wrapMode: Text.WordWrap
            visible: displayModel.count === 0
            text: {
              if (root.stateLoading && !root.stateReady) return strings.t("console.loading")
              if (root.viewMode === "history") return strings.t("console.emptyHistory")
              if (root.viewMode === "folder") return strings.t("console.emptyFolder")
              return strings.t("console.emptyQueue")
            }
            color: Util.alpha(root.foreground, 0.65)
            font.family: root.fontFamily
            font.pixelSize: Style.font.body
          }
        }

        // Footer hints / status line
        Text {
          textFormat: Text.PlainText
          width: parent.width
          height: root.footerHeight
          verticalAlignment: Text.AlignVCenter
          text: root.footerText
          color: root.statusNotice ? root.selectedText : Util.alpha(root.foreground, 0.6)
          font.family: root.fontFamily
          font.pixelSize: Style.font.caption
          elide: Text.ElideRight
        }
      }
    }
  }
}

//! Разметка окна и Трея. Оба посылают одни и те же имена команд в `command`.
//! Состояние приходит только из Go через свойство `s`.
slint::slint! {
    #[edition = "1.19"]

    export { Labels, ServerRow, TrayServer, Fact, SourcePanel, RepairPanel, Settings, Method, Screen } from "src/types.slint";
    import { Labels, ServerRow, TrayServer, Fact, SourcePanel, RepairPanel, Settings, Method, Screen } from "src/types.slint";

    import { GameSplash, GameBridge } from "src/game/game.slint";
    export { GameBridge } from "src/game/game.slint";
    export { StartupBridge } from "src/startup_settings/startup.slint";
    import { ParityPages, PagesBridge, RoutingBridge, ProtectionBridge, ManualInput, LinkCheck } from "src/parity_pages/pages.slint";
    export { LinkCheck, PagesBridge, PageRow, RouteItem, SavedRouteRow, RoutingBridge, ProtectionBridge } from "src/parity_pages/pages.slint";
    import { TelemetryPage, TelemetryBridge } from "src/telemetry_page/telemetry.slint";
    export { TelemetryBridge } from "src/telemetry_page/telemetry.slint";
    import { NavItem, Simple, Pressable, DialogButton } from "src/simple.slint";
    export { QtReturnWindow } from "src/qt_return.slint";
    export { QtWizardWindow } from "src/qt_wizard.slint";
    export { Simple } from "src/simple.slint";
    import { ScrollView } from "std-widgets.slint";
    import { Home } from "src/home.slint";
    import { Onboarding } from "src/onboarding.slint";

    component Body inherits Text {
        font-size: 14px; color: Simple.ink; wrap: word-wrap;
    }

    component Muted inherits Text {
        font-size: 13px; color: Simple.ink; opacity: 0.72; wrap: word-wrap;
    }

    // Подпись и значение. Значение переносится, а не обрезается: многоточие в Slint сдвигало короткие строки.
    component Row inherits HorizontalLayout {
        in property <string> label;
        in property <string> value;
        in property <bool> subscription;
        spacing: root.subscription ? 16px : 12px;
        accessible-role: text;
        accessible-label: label + ": " + value;
        Text { text: root.label; color: Simple.ink; opacity: 0.72; font-size: 14px;
               width: root.subscription ? 110px : 140px; vertical-alignment: top;
               wrap: word-wrap; accessible-role: none; }
        Text { text: root.value; color: Simple.ink; font-size: 14px; horizontal-stretch: 1;
               wrap: root.subscription ? char-wrap : word-wrap; accessible-role: none; }
    }

    // Модальный диалог поверх окна. Фон перехватывает щелчки, фокус держит содержимое.
    component Modal inherits Rectangle {
        in property <string> label;
        width: 100%;
        height: 100%;
        background: Simple.scrim;
        in property <bool> dismiss-outside;
        callback outside-click();
        changed dismiss-outside => { scrim.armed = false; }
        // A grab can end on the other side of the card. Only an uninterrupted
        // click on the scrim can dismiss, never a drag, scroll or blank card space.
        scrim := TouchArea {
            property <bool> armed;
            private property <bool> outside: self.mouse-x < card.x || self.mouse-x >= card.x + card.width
                || self.mouse-y < card.y || self.mouse-y >= card.y + card.height;
            private property <bool> stationary: abs(self.mouse-x - self.pressed-x) < 3px
                && abs(self.mouse-y - self.pressed-y) < 3px;
            pointer-event(ev) => {
                if ev.kind == PointerEventKind.down {
                    self.armed = root.dismiss-outside && ev.button == PointerEventButton.left && self.outside;
                }
                if ev.kind == PointerEventKind.cancel { self.armed = false; }
            }
            moved => { if !self.outside || !self.stationary { self.armed = false; } }
            scroll-event(ev) => {
                self.armed = false;
                return root.dismiss-outside ? accept : reject;
            }
            clicked => {
                if self.armed && root.dismiss-outside && self.outside && self.stationary { root.outside-click(); }
            }
        }
        card := Rectangle {
            width: min(parent.width - 22px, 480px);
            height: body.preferred-height;
            x: (parent.width - self.width) / 2;
            y: (parent.height - self.height) / 2;
            background: Simple.dark ? #32282b : #f3f1f7;
            border-radius: 24px;
            border-width: 1px;
            border-color: Simple.line;
            accessible-role: groupbox;
            accessible-label: root.label;
            body := VerticalLayout {
                padding: 22px;
                spacing: 12px;
                @children
            }
        }
    }

    export struct TrayMode {
        key: string, title: string, current: string, revision: string,
        live: bool, enabled: bool,
    }

    export component CrownTray inherits SystemTrayIcon {
        in property <image> picture;
        in property <string> tip;
        in property <string> status;
        in property <string> window-label;
        in property <string> window-action;
        in property <string> cta-label;
        in property <bool> cta-enabled;
        in property <string> quit-label;
        in property <string> server-title;
        in property <bool> server-enabled;
        in property <string> server-hint;
        in property <[TrayServer]> servers;
        in property <string> all-servers;
        in property <string> mode-title;
        in property <[TrayMode]> modes;
        in property <string> paste-title;
        in property <bool> paste-enabled;
        callback choose-mode(TrayMode);
        callback paste();
        callback command(string);
        callback select-server(string);
        icon: picture;
        tooltip: tip;
        clicked => { root.command("show"); }
        Menu {
            MenuItem { title: root.status; enabled: false; }
            MenuItem { title: root.cta-label; enabled: root.cta-enabled; activated => { root.command("cta"); } }
            MenuSeparator {}
            Menu {
                title: root.server-title;
                enabled: root.server-enabled;
                if root.server-hint != "": MenuItem { title: root.server-hint; enabled: false; }
                if root.server-hint != "": MenuSeparator {}
                for row in root.servers: MenuItem {
                    title: row.title;
                    enabled: row.enabled;
                    activated => { root.select-server(row.id); }
                }
                MenuSeparator {}
                MenuItem { title: root.all-servers; activated => { root.command("servers"); } }
            }
            Menu {
                title: root.mode-title;
                enabled: root.modes.length > 0;
                for row in root.modes: MenuItem {
                    title: row.title;
                    enabled: row.enabled;
                    checkable: true;
                    checked: row.current == row.key;
                    activated => {
                        // MenuItem toggles before activation. Only Go can commit a mode.
                        self.checked = row.current == row.key;
                        root.choose-mode(row);
                    }
                }
            }
            MenuSeparator {}
            MenuItem { title: root.paste-title; enabled: root.paste-enabled; activated => { root.paste(); } }
            MenuItem { title: root.window-label; activated => { root.command(root.window-action); } }
            MenuSeparator {}
            MenuItem { title: root.quit-label; activated => { root.command("quit"); } }
        }
    }

    export struct WorkInsets { left: float, top: float, right: float, bottom: float }

    export component CrownWindow inherits Window {
        in property <WorkInsets> work-insets;
        title: root.russian ? "Корона" : "Crown";
        default-font-size: 15px;
        icon: root.picture;
        preferred-width: 980px;
        preferred-height: 680px;
        out property <length> minimum-client-edge: 680px;
        min-width: root.minimum-client-edge;
        min-height: root.minimum-client-edge;
        background: Simple.surface;
        in property <image> picture;
        in property <Labels> t;
        in property <Screen> s;
        in property <string> elapsed;
        in property <string> down;
        in property <string> up;
        in property <bool> tray-ok: true;
        in property <string> notice;
        in property <string> service-loss;
        in property <string> inbox;
        in property <RepairPanel> repair;
        in property <bool> has-stream;
        in property <string> sources-label;
        in property <SourcePanel> source;
        in property <bool> answer-ready: true;
        in property <bool> game-enabled;
        in property <bool> window-shown;
        in property <bool> window-focused: true;
        in property <bool> system-proxy;
        in property <string> display-address;
        in property <bool> own-group;
        in property <bool> tun;
        in property <Method> tun-method;
        in property <bool> method-locked;
        in property <bool> tun-available;
        in property <bool> busy;
        in property <bool> warning;
        in property <string> ping;
        in property <string> route-title;
        in property <string> route-detail;
        in property <bool> route-warning;
        in property <int> rule-count;
        in property <bool> rules-paused;
        in property <string> guard-warning;
        in property <bool> failed;
        in property <bool> refresh-failed;
        in property <string> plan-name;
        in property <string> plan-usage;
        in property <string> plan-notice;
        in property <string> question;
        in property <bool> clipboard-question;
        in-out property <bool> welcome-interrupted;
        out property <bool> welcome-visible: root.window-shown && root.window-focused && !root.minimized
            && root.page == 0 && !root.adding && root.step == 0 && !root.invalid-import && !GameBridge.intro;
        // The retiring question may still be in the accessibility tree when
        // the next snapshot clears the local import and clipboard flags.
        property <string> import-title: root.s.pending == "" ? "" : root.clipboard-question
            ? (root.russian ? "Добавить из буфера обмена?" : "Add from the clipboard?")
            : root.local-import == "" ? root.t.confirm-title : (root.russian ? "Добавить серверы?" : "Add servers?");
        // A question can survive closing to the tray. Only time spent in
        // the foreground counts towards enabling the affirmative action.
        private property <bool> answer-active: root.s.pending != "" && root.window-shown
            && root.window-focused && !root.minimized;
        private property <bool> armed;
        public function reset-answer() {
            root.focus-confirm = false;
            root.armed = false;
            if root.answer-active { arm.restart(); }
        }
        changed question => { root.reset-answer(); }
        changed answer-active => { root.reset-answer(); }
        arm := Timer {
            running: root.answer-active && !root.armed;
            interval: 800ms;
            triggered => { root.armed = root.answer-active; }
        }
        in property <float> plan-left: -1;
        in property <string> local-import;
        in property <string> storage-only;
        callback pause-game();
        property <bool> focus-confirm;
        function tab-answer() { root.focus-confirm = root.armed && !root.focus-confirm; }
        callback cancel-input() -> bool;
        private property <bool> compact: keys.width < 681px;
        out property <bool> russian: root.language-index == 0;
        private property <int> previous-page: 0;
        private property <int> last-page: 0;
        private property <bool> direct-history;
        private property <bool> restore-history;
        changed page => {
            if root.page != 6 {
                root.direct-history = false;
                TelemetryBridge.reading = false;
            }
            if root.page != 2 { root.restore-history = false; }
            if root.page != 4 && RoutingBridge.saved-page { RoutingBridge.confirm = false; }
            if root.last-page == 0 && root.page != 0 && root.game-enabled { root.pause-game(); }
            if root.last-page != 3 && root.last-page != 5 && root.last-page != 6 {
                root.previous-page = root.last-page;
            }
            root.last-page = root.page;
            if root.page != 3 { root.adding = false; }
        }
        function navigate(index: int) {
            if root.dialog-open || root.adding { return; }
            if root.page == 1 { PagesBridge.dismiss-parameters(); PagesBridge.dismiss-removal(); }
            if index == 1 && root.source.title != "" { root.command("closesources"); }
            root.adding = false;
            root.page = index;
            root.focus-page();
        }
        function open-source(target: string) {
            if root.dialog-open || root.adding { return; }
            root.navigate(1);
            if target != "" {
                PagesBridge.card("show", target, PagesBridge.card-revision, "");
            } else {
                root.command("sources");
            }
        }
        in property <[ServerRow]> servers;
        in property <string> servers-hint;
        in property <string> servers-summary;
        in property <Settings> settings;
        in property <string> switch-method;
        in property <string> switch-action;
        in property <string> switch-note;
        in property <[Fact]> facts;
        in property <int> language-index;
        // -1 — ошибка загрузки, 0 — нет, 1 — сводка, 2 — «Как подключаться?», 3 — «Что идёт через Crown».
        in property <int> step;
        in property <string> download-error;
        in property <bool> first-import;
        in property <[Fact]> summary;
        in property <bool> first-subscription;
        in property <bool> personal-import;
        in property <[string]> summary-enabled;
        in property <Method> proxy-method;
        in property <Method> system-method;
        in-out property <int> page;
        in-out property <bool> adding;
        in property <bool> invalid-import;
        callback dismiss-invalid-import();
        changed adding => {
            if !root.adding {
                root.draft = "";
                if root.page == 3 && !root.dialog-open { root.guard-input-close(); }
            }
        }
        in-out property <string> draft;
        callback command(string);
        pure callback check-link(string, bool) -> LinkCheck;
        callback submit(string);
        callback toggle-language();
        callback select-server(string);
        callback set-language(int);
        callback onboarding(string);
        forward-focus: keys;

        // A conditional page can destroy its focused button. Give the
        // shortcut handler a target until the next Tab or pointer action.
        private property <bool> dialog-open: root.service-loss != "" || root.s.pending != ""
            || root.step != 0 || root.invalid-import;
        private property <bool> download-failed: root.step == -1 && root.s.pending == "";
        private property <bool> failure-active: root.download-failed && root.window-shown
            && root.window-focused && !root.minimized;
        // A second click must not land on the underlying power button.
        private property <bool> returning;
        private property <bool> swallow-repeat;
        // Keep the second click off Add and Paste without blocking keyboard navigation.
        private property <bool> input-shield;
        function guard-input-close() {
            root.input-shield = true;
            after-input.restart();
        }
        after-input := Timer {
            interval: 450ms; running: root.input-shield;
            triggered => { root.input-shield = false; }
        }
        after-ack := Timer {
            interval: 450ms; running: root.returning;
            triggered => { root.returning = false; }
        }
        function acknowledge-failure() {
            if root.failure-active {
                root.returning = true;
                root.swallow-repeat = true;
                after-ack.restart();
                root.command("acknowledge-failure");
                root.focus-page();
            }
        }
        private property <bool> subscription-visible: root.first-subscription && root.step == 1
            && root.s.pending == "" && !root.invalid-import && !root.adding && !GameBridge.intro
            && root.window-shown && root.window-focused && !root.minimized;
        out property <bool> can-present-addition: root.window-shown && root.window-focused
            && !root.minimized && !root.adding && !root.dialog-open && !GameBridge.intro;
        // Keep the game viewport stable and leave modal confirmations in control.
        // The owner retains the alert until history is opened or consent changes.
        private property <bool> alert-visible: TelemetryBridge.mode == "enabled"
            && TelemetryBridge.alert-sequence != "" && !TelemetryBridge.alert-opened
            && root.can-present-addition && !root.returning
            && (root.page != 0 || (!GameBridge.playing && GameBridge.panel == 0))
            && (root.page != 1 || (!PagesBridge.removal-waiting && !PagesBridge.removal-guard
                && PagesBridge.removal-session == "" && PagesBridge.parameter-session == ""))
            && (root.page != 2 || ProtectionBridge.confirm == "")
            && (root.page != 4 || (!RoutingBridge.confirm && !RoutingBridge.picking))
            && (root.page != 5 || !root.repair.running);
        private property <bool> alert-focused;
        changed alert-visible => {
            if !root.alert-visible && root.alert-focused {
                root.alert-focused = false;
                if root.can-present-addition && TelemetryBridge.alert-sequence == "" { root.focus-page(); }
            }
        }
        function guard-history-click() {
            root.returning = true;
            root.swallow-repeat = true;
            after-ack.restart();
        }
        function open-history(from-alert: bool) {
            if from-alert {
                if !root.alert-visible { return; }
            } else if root.page != 2 || PagesBridge.settings-tab != 2 || !root.can-present-addition
                || root.returning || !TelemetryBridge.history-available { return; }
            // Set the destination before mounting the page so it skips the overview refresh.
            root.direct-history = true;
            TelemetryBridge.reading = true;
            root.guard-history-click();
            root.navigate(6);
            TelemetryBridge.command("telemetryhistory");
        }
        function telemetry-back() {
            if root.page != 6 || root.dialog-open { return; }
            if TelemetryBridge.reading && !root.direct-history {
                TelemetryBridge.reading = false;
                return;
            }
            if root.direct-history {
                PagesBridge.settings-tab = 2;
                root.restore-history = true;
                root.guard-history-click();
            }
            root.navigate(2);
        }
        callback present-addition();
        changed can-present-addition => { if root.can-present-addition { root.present-addition(); } }
        out property <bool> removal-visible: root.page == 1 && root.source.title != ""
            && root.has-stream && root.window-shown && !root.minimized && !root.dialog-open;
        changed removal-visible => { if !root.removal-visible { PagesBridge.dismiss-parameters(); PagesBridge.dismiss-removal(); } }
        // All subscription headings share the next change of label. Catch up on reveal.
        out property <bool> server-times-visible: root.page == 1 && root.source.title == ""
            && root.step == 0 && root.window-shown && !root.minimized && !root.dialog-open;
        changed server-times-visible => { if root.server-times-visible { PagesBridge.tick-updates(); } }
        Timer {
            interval: max(1, PagesBridge.update-delay) * 1000ms;
            running: root.server-times-visible && PagesBridge.update-delay > 0;
            triggered => { if self.running { PagesBridge.tick-updates(); } }
        }
        // Welcome has a splash but no playable field. Hide and minimize still end it.
        out property <bool> intro-allowed: root.game-enabled && root.page == 0 && !root.dialog-open
            && root.window-shown && !root.minimized;
        changed intro-allowed => {
            if !root.intro-allowed && GameBridge.intro { GameBridge.input("skip", 0); }
        }
        out property <bool> game-active: root.page == 0 && root.game-enabled && !root.s.welcome
            && !root.dialog-open && root.window-shown && root.window-focused && !root.minimized;
        // Switching Home to Welcome can destroy HomeGame before its own callbacks run.
        changed game-active => { if !root.game-active { root.pause-game(); } }
        changed dialog-open => { if !root.dialog-open && root.page != 3 { root.focus-page(); } }
        function focus-page() {
            if !root.dialog-open && !root.adding { keys.focus(); }
        }

        keys := FocusScope {
            // Derive the form from the viewport, never the viewport from the form.
            x: root.width * root.work-insets.left;
            y: root.height * root.work-insets.top;
            width: root.width - self.x - root.width * root.work-insets.right;
            height: root.height - self.y - root.height * root.work-insets.bottom;
            capture-key-pressed(ev) => {
                // A second key after dismissing an import must not skip the
                // onboarding step before the answer guard expires.
                if root.step > 0 && !root.answer-ready && (ev.text == Key.Escape
                    || ev.text == Key.Tab || ev.text == Key.Return || ev.text == " ") { return accept; }
                if ev.text == Key.Escape && ev.repeat { return accept; }
                if root.swallow-repeat && (ev.text == Key.Return || ev.text == " ") {
                    if ev.repeat { return accept; }
                    root.swallow-repeat = false;
                }
                if root.download-failed {
                    if ev.modifiers.control && (ev.text == "q" || ev.text == "Q") { root.command("quit"); return accept; }
                    if !ev.repeat && (ev.text == Key.Escape || ev.text == Key.Return || ev.text == " ") {
                        root.acknowledge-failure();
                    }
                    return accept;
                }
                if ev.text == Key.Escape && root.removal-visible && PagesBridge.parameter-session != "" {
                    if !ev.repeat { PagesBridge.cancel-parameters(PagesBridge.parameter-session); }
                    return accept;
                }
                if root.s.pending != "" && ev.text == Key.Tab {
                    if root.answer-active && root.answer-ready && !ev.repeat { root.tab-answer(); }
                    return accept;
                }
                if (root.step == 1 || root.invalid-import || root.service-loss != "") && ev.text == Key.Tab { return accept; }
                return reject;
            }
            key-pressed(ev) => {
                if ev.modifiers.control && (ev.text == "q" || ev.text == "Q") { root.command("quit"); return accept; }
                if root.service-loss != "" { return accept; }
                if ev.text == Key.Escape {
                    if root.subscription-visible {
                        if !ev.repeat { root.onboarding("next"); }
                        return accept;
                    }
                    // Escape cancels the current read without also leaving the page.
                    if root.cancel-input() && !root.dialog-open && !root.adding { return accept; }
                    if root.s.pending != "" { root.command("cancel"); return accept; }
                    if root.invalid-import { root.dismiss-invalid-import(); return accept; }
                    if root.step > 0 { root.onboarding("close"); return accept; }
                    if root.page == 4 && RoutingBridge.saved-page && RoutingBridge.confirm {
                        RoutingBridge.decide(false); root.focus-page(); return accept;
                    }
                    if root.page == 0 && GameBridge.intro { GameBridge.input("skip",0); return accept; }
                    if root.page == 0 && GameBridge.panel != 0 { GameBridge.panel = 0; root.focus-page(); return accept; }
                    if root.adding { root.adding = false; return accept; }
                    if root.page == 6 { root.telemetry-back(); return accept; }
                    if root.page == 3 || root.page == 5 { root.navigate(root.previous-page); return accept; }
                    if root.page == 1 && (PagesBridge.removal-waiting || PagesBridge.removal-session != "") {
                        PagesBridge.dismiss-removal(); root.focus-page(); return accept;
                    }
                    if root.page == 1 && root.source.title != "" {
                        if !ev.repeat { root.command("closesources"); }
                        return accept;
                    }
                }
                if ev.modifiers.control && !root.dialog-open {
                    if ev.text == "1" { root.navigate(0); return accept; }
                    if ev.text == "2" { root.navigate(1); return accept; }
                    if ev.text == "3" { root.navigate(2); return accept; }
                    if ev.text == "4" { root.navigate(4); return accept; }
                    if ev.text == "5" { root.navigate(3); return accept; }
                }
                return reject;
            }

            // No controls from the last snapshot should remain reachable after a write failure.
            if root.service-loss != "": Modal {
                label: root.s.heading;
                Text {
                    text: root.service-loss; wrap: word-wrap; color: Simple.ink;
                    font-size: 20px; font-weight: 600; accessible-live-region: polite;
                }
                HorizontalLayout {
                    alignment: end;
                    DialogButton {
                        text: root.t.quit; primary: true; filled-pill-focus: true;
                        accessible-description: root.service-loss;
                        init => { self.focus(); }
                        clicked => { root.command("quit"); }
                    }
                }
            }

            if root.service-loss == "": VerticalLayout {
                // Предупреждения над всем окном, в том числе над знакомством.
                if !root.tray-ok: Rectangle {
                    vertical-stretch: 0;
                    background: #b0285a22;
                    HorizontalLayout {
                        padding: 10px;
                        padding-left: 16px;
                        spacing: 12px;
                        Text {
                            text: root.t.no-tray; wrap: word-wrap; color: Simple.ink; font-size: 13px;
                            vertical-alignment: center; horizontal-stretch: 1;
                            accessible-live-region: polite;
                        }
                        DialogButton {
                            text: root.t.quit; accessible-description: root.t.no-tray;
                            clicked => { root.command("quit"); }
                        }
                    }
                }
                if root.notice != "" || (root.s.pending == "" && root.inbox != ""): Rectangle {
                    vertical-stretch: 0;
                    background: #c4233a26;
                    HorizontalLayout {
                        padding: 12px;
                        padding-left: 16px;
                        Text {
                            text: root.notice != "" ? root.notice : root.inbox; wrap: word-wrap; color: Simple.ink; font-size: 14px;
                            accessible-live-region: polite;
                        }
                    }
                }

                if root.alert-visible: alert := Pressable {
                    height: 42px;
                    private property <string> summary: root.russian
                        ? "Изменения администратора · " + TelemetryBridge.alert-ru
                        : "Administrator changes · " + TelemetryBridge.alert-en;
                    private property <string> action: root.russian ? "Открыть историю" : "View history";
                    label: self.summary + ". " + self.action;
                    accessible-live-region: polite;
                    background: self.hovered ? Simple.primary-container : Simple.selected;
                    changed focused => { root.alert-focused = self.focused; }
                    clicked => { root.open-history(true); }
                    HorizontalLayout {
                        padding-left: 16px; padding-right: 16px; spacing: 10px;
                        VerticalLayout {
                            alignment: center;
                            Image { width: 18px; height: 18px; source: @image-url("src/icons/time.svg");
                                colorize: Simple.on-selected; accessible-role: none; }
                        }
                        Text {
                            text: alert.summary; font-size: 13px; color: Simple.on-selected;
                            vertical-alignment: center; horizontal-stretch: 1;
                            min-width: 0px; overflow: elide; accessible-role: none;
                        }
                        Text {
                            text: alert.action; font-size: 13px; font-weight: 600;
                            vertical-alignment: center; color: Simple.on-selected; accessible-role: none;
                        }
                    }
                }

                if root.step < 2: HorizontalLayout {
                    vertical-stretch: 1;

                    Rectangle {
                        width: root.compact ? 60px : 201px;
                        background: Simple.rail;
                        Rectangle { x: parent.width - 1px; width: 1px; background: Simple.line; }
                        VerticalLayout {
                            padding: root.compact ? 6px : 12px;
                            padding-top: root.compact ? 12px : 14px;
                            padding-bottom: root.compact ? 12px : 14px;
                            spacing: 5px;
                            accessible-role: list;
                            accessible-label: root.t.nav;
                            NavItem {
                                compact: root.compact; current: root.t.current; selected: root.page == 0;
                                glyph: @image-url("src/icons/home.svg"); title: root.t.home;
                                clicked => { root.navigate(0); }
                            }
                            NavItem {
                                compact: root.compact; current: root.t.current; selected: root.page == 1;
                                glyph: @image-url("src/icons/globe.svg"); title: root.t.servers;
                                clicked => { root.navigate(1); }
                            }
                            NavItem {
                                compact: root.compact; current: root.t.current; selected: root.page == 4;
                                glyph: @image-url("src/icons/route.svg"); title: root.russian ? "Маршрутизация" : "Routing";
                                clicked => { root.navigate(4); }
                            }
                            NavItem {
                                compact: root.compact; current: root.t.current; selected: root.page == 2 || root.page == 6;
                                glyph: @image-url("src/icons/sliders.svg"); title: root.t.settings;
                                clicked => { root.navigate(2); }
                            }
                            Rectangle { height: 4px; }
                            NavItem {
                                compact: root.compact; action: true;
                                glyph: @image-url("src/icons/plus.svg"); title: root.russian ? "Добавить" : "Add";
                                clicked => { root.navigate(3); }
                            }
                            Rectangle { vertical-stretch: 1; }
                            if !root.has-stream || root.plan-name == "": HorizontalLayout {
                                padding-left: 8px; padding-right: 8px; spacing: 8px;
                                alignment: root.compact ? center : start;
                                height: root.compact ? 8px : 16px;
                                VerticalLayout {
                                    alignment: center;
                                    Rectangle {
                                        width: 8px; height: 8px; border-radius: 4px;
                                        background: root.warning || root.busy ? Simple.warning : root.s.stats ? Simple.good : Simple.outline;
                                    }
                                }
                                if !root.compact: Text {
                                    text: root.s.welcome ? (root.russian ? "Отключено" : "Disconnected") : root.s.heading;
                                    color: Simple.muted; font-size: 13px; vertical-alignment: center;
                                }
                            }
                            if root.has-stream && root.plan-name != "": Pressable {
                                height: root.compact ? 42px : 74px;
                                label: root.sources-label + ". " + root.plan-name;
                                background: self.hovered ? Simple.hover : Simple.surface;
                                border-color: Simple.line; border-width: 1px; border-radius: 8px;
                                clicked => { root.open-source(PagesBridge.home-card); }
                                Image {
                                    source: @image-url("src/icons/more.svg"); colorize: Simple.ink;
                                    x: root.compact ? (parent.width - self.width) / 2 : parent.width - 27px;
                                    y: root.compact ? 12px : 8px; width: 18px; height: 18px;
                                }
                                if !root.compact: Text {
                                    x: 10px; y: 8px; width: parent.width - 40px;
                                    text: root.plan-name; font-weight: 600; font-size: 14px; color: Simple.ink; overflow: elide;
                                }
                                if root.plan-left >= 0: Rectangle {
                                    x: 10px; y: root.compact ? 30px : 34px;
                                    width: parent.width - 20px; height: 4px; background: Simple.line; border-radius: 2px;
                                    Rectangle { x: 0px; width: parent.width * root.plan-left; border-radius: 2px; background: Simple.primary; }
                                }
                                if !root.compact: Text {
                                    x: 10px; y: 40px; width: parent.width - 20px;
                                    text: root.plan-usage != "" ? root.plan-usage :
                                        (root.russian ? "Лимит не указан" : "Quota not reported");
                                    font-size: 12px; color: Simple.muted; wrap: word-wrap;
                                }
                            }
                            NavItem {
                                compact: root.compact; current: root.t.current; selected: root.page == 5;
                                glyph: @image-url("src/icons/wrench.svg"); title: root.russian ? "Починка" : "Repair";
                                clicked => { root.navigate(5); }
                            }
                        }
                    }
                    Rectangle {
                        horizontal-stretch: 1; clip: true;
                        if root.page == 0: Home {
                            init => { root.focus-page(); }
                            s: root.s; t: root.t; settings: root.settings;
                            display-address: root.display-address; own-group: root.own-group;
                            compact: root.compact; russian: root.russian; game-enabled: root.game-enabled;
                            active: root.game-active; dialog-open: root.dialog-open;
                            busy: root.busy; warning: root.warning;
                            // Keep other providers' notices visible alongside a refresh failure.
                            plan-notice: root.refresh-failed && root.guard-warning == ""
                                && PagesBridge.problem-card != "" && PagesBridge.problem-card == PagesBridge.home-card
                                ? "" : root.plan-notice;
                            problem-source: root.refresh-failed ? PagesBridge.problem-source : "";
                            plan-source: PagesBridge.plan-source;
                            open-problem => { root.open-source(PagesBridge.problem-card); }
                            route-title: root.route-title; route-detail: root.route-detail; route-warning: root.route-warning;
                            rule-count: root.rule-count; rules-paused: root.rules-paused;
                            refresh-failed: root.refresh-failed;
                            failed: root.failed; guard-warning: root.guard-warning;
                            tun: root.tun; system-proxy: root.system-proxy; ping: root.ping;
                            elapsed: root.elapsed; down: root.down; up: root.up;
                            navigate(i) => { if i == 2 { PagesBridge.settings-tab = 0; } root.navigate(i); }
                            command(name) => { root.command(name); }
                            add-link => { root.adding = true; root.page = 3; }
                            routing(tab) => { PagesBridge.routing-tab = tab; root.navigate(4); }
                        }
                        if root.page >= 1 && root.page <= 5: ParityPages {
                            t: root.t; s: root.s; servers: root.servers; servers-hint: root.servers-hint;
                            servers-summary: root.servers-summary; source: root.source; sources-label: root.sources-label;
                            has-stream: root.has-stream; settings: root.settings; switch-method: root.switch-method; tun: root.tun;
                            switch-action: root.switch-action; switch-note: root.switch-note; facts: root.facts;
                            language-index: root.language-index; repair: root.repair; dark: Simple.dark;
                            russian: root.russian; previous-page: root.previous-page; compact: root.compact;
                            page <=> root.page; adding <=> root.adding; dialog-open: root.dialog-open;
                            command(name) => { root.command(name); }
                            select-server(id) => { root.select-server(id); }
                            set-language(i) => { root.set-language(i); }
                            focus-page => { root.focus-page(); }
                            restore-history <=> root.restore-history;
                            open-history => { root.open-history(false); }
                        }
                        if root.page == 6: TelemetryPage {
                            can-focus: root.can-present-addition;
                            russian: root.russian; dark: Simple.dark; back => { root.telemetry-back(); }
                        }
                    }
                }

                // Знакомство на всё окно, как в макете: без боковой панели.
                if root.step >= 2: Onboarding {
                    interrupted: root.s.pending != "" || !root.answer-ready;
                    vertical-stretch: 1;
                    t: root.t; settings: root.settings; russian: root.russian;
                    tun: root.tun; tun-method: root.tun-method; tun-available: root.tun-available;
                    supports-switch: !root.method-locked && root.has-stream && root.switch-method != "";
                    can-switch: self.supports-switch && root.s.can-add;
                    system-proxy: root.system-proxy; method-step: root.step == 2;
                    system: root.system-method; proxy: root.proxy-method;
                    finish(action) => { if action == "routing" { PagesBridge.routing-tab = 0; }
                        if action == "settings" { PagesBridge.settings-tab = 0; }
                        root.onboarding(action); }
                    command(name) => { root.command(name); }
                }
            }

            if root.adding && root.page == 3 && !root.dialog-open: Modal {
                label: root.russian ? "Ввести ссылку" : "Enter a link";
                dismiss-outside: root.window-shown && root.window-focused && !root.minimized;
                outside-click => { root.guard-input-close(); root.adding = false; }
                ManualInput {
                    draft <=> root.draft;
                    check: root.check-link(root.draft, root.russian);
                    available-height: keys.height - 60px;
                    russian: root.russian; can-add: root.s.can-add;
                    cancel => { root.adding = false; }
                    submit(value) => { root.submit(value); }
                }
            }

            if (root.returning || (root.input-shield && root.page == 3 && !root.adding)) && !root.dialog-open: TouchArea { }

            if root.download-failed: failure := Modal {
                dismiss-outside: root.failure-active;
                outside-click => { root.acknowledge-failure(); }
                label: root.russian ? "Не удалось добавить подписку" : "Could not add the subscription";
                Text {
                    text: failure.label;
                    font-size: 22px; font-weight: 600; color: Simple.ink; wrap: word-wrap;
                    accessible-live-region: polite;
                }
                Body {
                    text: root.download-error != "" ? root.download-error : root.russian
                        ? "Подписка не загрузилась, поэтому ничего не добавлено. Проверьте ссылку и подключение к интернету, затем добавьте подписку ещё раз."
                        : "The subscription did not load, so nothing was added. Check the link and your internet connection, then add the subscription again.";
                }
                HorizontalLayout {
                    alignment: end;
                    DialogButton {
                        text: "OK"; primary: true; filled-pill-focus: true;
                        in property <bool> active: root.failure-active;
                        changed active => { if self.active { self.focus(); } }
                        init => { self.focus(); }
                        clicked => { root.acknowledge-failure(); }
                    }
                }
            }

            if root.invalid-import && root.s.pending == "" && root.step == 0: Modal {
                label: root.russian ? "Это не ссылка от VPN-сервиса" : "This is not a VPN service link";
                Text {
                    text: root.russian ? "Это не ссылка от VPN-сервиса" : "This is not a VPN service link";
                    font-size: 22px; font-weight: 600; color: Simple.ink; wrap: word-wrap;
                    accessible-live-region: polite;
                }
                Body {
                    text: root.russian ? "Не удалось проверить ссылку. Ничего не добавлено. Скопируйте ссылку на подписку или сервер, которую выдал ваш VPN-сервис." :
                        "It does not look like a link from a VPN service, so nothing was added. Copy the subscription or server link your VPN service gave you.";
                }
                HorizontalLayout {
                    alignment: end;
                    DialogButton { text: "OK"; init => {self.focus();} clicked => {root.dismiss-invalid-import();} }
                }
            }

            if root.step == 1 && root.s.pending == "": summary-dialog := Modal {
                dismiss-outside: root.subscription-visible;
                outside-click => { root.onboarding("next"); }
                label: root.personal-import ? (root.russian ? "Импорт завершён" : "Import complete")
                    : root.first-subscription || root.first-import ? root.t.added-title : root.t.updated-title;
                Text {
                    text: summary-dialog.label;
                    font-size: 20px; font-weight: 600; color: Simple.ink; wrap: word-wrap;
                    accessible-live-region: polite;
                }
                // Keep the sole action outside the scrollable facts, including at the minimum height.
                summary-scroll := ScrollView {
                    height: min(max(50px, keys.height - 166px), details.preferred-height + 4px);
                    content-width: self.visible-width;
                    content-height: details.preferred-height;
                    details := VerticalLayout {
                        x: 0px; y: 0px;
                        width: summary-scroll.visible-width;
                        height: self.preferred-height;
                        spacing: root.first-subscription ? 6px : 12px;
                        padding-right: root.first-subscription ? 14px : 0px;
                        for fact in root.summary: Row {
                            label: fact.label; value: fact.value; subscription: root.first-subscription;
                        }
                        if root.summary-enabled.length > 0: VerticalLayout {
                            padding-top: 6px; spacing: 8px;
                            Text {
                                text: root.russian ? "Мы включили:" : "We turned on:";
                                font-size: 15px; font-weight: 600; color: Simple.ink;
                            }
                            for setting in root.summary-enabled: HorizontalLayout {
                                spacing: 10px;
                                Image {
                                    source: @image-url("src/icons/check.svg"); width: 18px; height: 18px;
                                    colorize: Simple.good; accessible-role: none;
                                }
                                Body { text: setting; horizontal-stretch: 1; }
                            }
                        }
                        if !root.first-subscription && (!root.personal-import || root.first-import): Body {
                            text: root.first-import ? root.t.added-next : root.t.updated-body;
                        }
                    }
                }
                FocusScope {
                    height: summary-actions.preferred-height;
                    key-pressed(ev) => {
                        let bottom = min(0px, summary-scroll.visible-height - summary-scroll.content-height);
                        if ev.text == Key.Home || ev.text == Key.End {
                            summary-scroll.content-y = ev.text == Key.Home ? 0px : bottom;
                            return accept;
                        }
                        if ev.text == Key.UpArrow || ev.text == Key.DownArrow || ev.text == Key.PageUp || ev.text == Key.PageDown {
                            let page = max(40px, summary-scroll.visible-height - 40px);
                            let delta = ev.text == Key.UpArrow ? 40px : ev.text == Key.DownArrow ? -40px :
                                ev.text == Key.PageUp ? page : -page;
                            summary-scroll.content-y = clamp(summary-scroll.content-y + delta, bottom, 0px);
                            return accept;
                        }
                        return reject;
                    }
                    summary-actions := HorizontalLayout {
                        alignment: end;
                        DialogButton {
                            text: root.first-import ? root.t.next : root.t.done;
                            primary: true; filled-pill-focus: true;
                            init => { self.focus(); }
                            clicked => { root.onboarding("next"); }
                        }
                    }
                }
            }

            if root.s.pending != "": Modal {
                label: root.import-title;
                Text {
                    text: root.import-title; font-size: 20px; font-weight: 600; color: Simple.ink;
                    wrap: word-wrap;
                    accessible-live-region: root.s.pending != "" ? AccessibleLiveness.polite : AccessibleLiveness.off;
                }
                if root.inbox != "": Text {
                    text: root.inbox; wrap: word-wrap; color: Simple.ink; font-size: 13px;
                    accessible-live-region: root.s.pending != "" && root.inbox != ""
                        ? AccessibleLiveness.polite : AccessibleLiveness.off;
                }
                Body { text: root.local-import != "" ? root.local-import : root.t.confirm-body; }
                if root.storage-only != "": Body { text: root.storage-only; color: Simple.warning; }
                if root.local-import == "": Text { text: root.s.pending; wrap: word-wrap; color: Simple.ink; font-size: 15px; font-weight: 600; }
                Muted { text: root.local-import == "" ? root.t.confirm-trust :
                    (root.russian ? "Добавляйте только серверы, источнику которых вы доверяете." : "Only add servers from a source you trust."); }
                HorizontalLayout {
                    spacing: 10px;
                    alignment: end;
                    DialogButton {
                        in property <bool> target: root.answer-active && !root.focus-confirm && root.answer-ready;
                        changed target => { if self.target { self.focus(); } }
                        text: root.t.cancel; enabled: root.answer-active && root.answer-ready;
                        init => { self.focus(); }
                        clicked => { root.command("cancel"); }
                    }
                    DialogButton {
                        in property <bool> target: root.focus-confirm && self.enabled;
                        changed target => { if self.target { self.focus(); } }
                        filled-pill-focus: true;
                        text: root.t.confirm; enabled: root.answer-active && root.answer-ready && root.armed;
                        primary: true; clicked => { if self.enabled { root.command("confirm"); } }
                    }
                }
            }
        }
        if root.game-enabled && root.window-shown && root.page == 0 && !root.dialog-open: GameSplash {
            x: keys.x; y: keys.y; width: keys.width; height: keys.height;
        }
        // A fast reply can expose another dialog or a page action under the
        // pointer. Cover the entire client area until the answer guard expires.
        if !root.answer-ready: TouchArea {
            x: keys.x; y: keys.y; width: keys.width; height: keys.height;
        }
    }
}

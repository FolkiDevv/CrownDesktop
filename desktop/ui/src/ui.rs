//! Разметка окна и Трея. Оба посылают одни и те же имена команд в `command`.
//! Состояние приходит только из Go через свойство `s`.
slint::slint! {
    #[edition = "1.19"]
    import { Button, LineEdit, Palette, ListView, ScrollView, ComboBox } from "std-widgets.slint";

    export struct Labels {
        add: string, add-title: string, url-label: string, import: string, back: string,
        server: string, group: string, elapsed: string, down: string, up: string, proxy: string,
        confirm-title: string, confirm-body: string, confirm-trust: string, confirm: string, cancel: string,
        language: string, language-switch: string, quit: string, no-tray: string,
        nav: string, home: string, servers: string, settings: string, choose: string,
        language-title: string, connection: string, method: string, address: string,
        permissions: string, about: string, current: string,
        welcome-title: string, welcome-body: string, stand-note: string, where-title: string, where-body: string,
        change-server: string, added-title: string, updated-title: string, added-next: string, updated-body: string,
        next: string, done: string, step-method: string, step-traffic: string,
        method-title: string, method-body: string, plus: string, minus: string,
        traffic-title: string, traffic-body: string,
    }

    export struct ServerRow { id: string, name: string, note: string, selected: bool, selectable: bool }
    export struct TrayServer { id: string, title: string, enabled: bool }
    export struct Fact { label: string, value: string }
    export struct Settings { method: string, address: string, scope: string, permissions: string }
    export struct Method { title: string, summary: string, pros: [string], cons: [string] }

    export struct Screen {
        heading: string, detail: string, error: string,
        cta-label: string, cta-enabled: bool,
        server: string, group: string,
        stats: bool, elapsed: string, down: string, up: string, proxy: string,
        can-add: bool, welcome: bool, pending: string,
    }

    component Section inherits Text {
        font-size: 16px; font-weight: 600; color: Palette.foreground; wrap: word-wrap; accessible-role: text;
    }

    component Title inherits Text {
        font-size: 26px; font-weight: 600; color: Palette.foreground; wrap: word-wrap;
    }

    component Body inherits Text {
        font-size: 14px; color: Palette.foreground; wrap: word-wrap;
    }

    component Muted inherits Text {
        font-size: 13px; color: Palette.foreground; opacity: 0.72; wrap: word-wrap;
    }

    component Card inherits Rectangle {
        background: Palette.alternate-background; border-radius: 12px; vertical-stretch: 0;
        border-width: 1px; border-color: Palette.border;
    }

    // Стандартная кнопка: фокус по Tab, Enter и пробел, роль для диктора.
    component NavButton inherits Button {
        in property <bool> current;
        in property <string> current-label;
        height: 38px;
        primary: root.current;
        accessible-label: root.current ? root.text + ", " + root.current-label : root.text;
    }

    component ServerLine inherits Rectangle {
        in property <ServerRow> item;
        in property <string> choose;
        callback select(string);
        height: line.preferred-height;
        line := HorizontalLayout {
            padding: 10px;
            padding-left: 14px;
            spacing: 12px;
            VerticalLayout {
                horizontal-stretch: 1;
                alignment: center;
                accessible-role: text;
                accessible-label: root.item.note == "" ? root.item.name : root.item.name + ". " + root.item.note;
                Text { text: root.item.name; color: Palette.foreground; font-size: 15px; wrap: word-wrap;
                       font-weight: root.item.selected ? 600 : 400; accessible-role: none; }
                if root.item.note != "": Text { text: root.item.note; color: Palette.foreground; opacity: 0.7;
                       font-size: 12px; wrap: word-wrap; accessible-role: none; }
            }
            if root.item.selected: Text { text: "✓"; font-size: 18px; color: Palette.accent-background;
                vertical-alignment: center; accessible-role: none; }
            if !root.item.selected && root.item.selectable: Button {
                text: root.choose;
                accessible-label: root.choose + ": " + root.item.name;
                clicked => { root.select(root.item.id); }
            }
        }
    }

    // Подпись и значение. Значение переносится, а не обрезается: многоточие в Slint сдвигало короткие строки.
    component Row inherits HorizontalLayout {
        in property <string> label;
        in property <string> value;
        spacing: 12px;
        accessible-role: text;
        accessible-label: label + ": " + value;
        Text { text: root.label; color: Palette.foreground; opacity: 0.72; font-size: 14px; width: 140px;
               wrap: word-wrap; accessible-role: none; }
        Text { text: root.value; color: Palette.foreground; font-size: 14px; horizontal-stretch: 1;
               wrap: word-wrap; accessible-role: none; }
    }

    component Bullet inherits HorizontalLayout {
        in property <string> mark;
        in property <string> prefix;
        in property <string> body;
        spacing: 8px;
        accessible-role: text;
        accessible-label: root.prefix + ": " + root.body;
        Text { text: root.mark; font-size: 14px; width: 16px; color: Palette.accent-background; accessible-role: none; }
        Text { text: root.body; font-size: 14px; color: Palette.foreground; wrap: word-wrap; horizontal-stretch: 1;
               accessible-role: none; }
    }

    // Модальный диалог поверх окна. Фон перехватывает щелчки, фокус держит содержимое.
    component Modal inherits Rectangle {
        in property <string> label;
        width: 100%;
        height: 100%;
        background: #00000099;
        TouchArea {}
        Rectangle {
            width: min(parent.width - 40px, 460px);
            height: body.preferred-height;
            x: (parent.width - self.width) / 2;
            y: (parent.height - self.height) / 2;
            background: Palette.background;
            border-radius: 14px;
            border-width: 1px;
            border-color: Palette.border;
            accessible-role: groupbox;
            accessible-label: root.label;
            body := VerticalLayout {
                padding: 22px;
                spacing: 12px;
                @children
            }
        }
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
            MenuItem { title: root.window-label; activated => { root.command(root.window-action); } }
            MenuSeparator {}
            MenuItem { title: root.quit-label; activated => { root.command("quit"); } }
        }
    }

    export component CrownWindow inherits Window {
        title: "Crown";
        icon: root.picture;
        preferred-width: 760px;
        preferred-height: 620px;
        min-width: 600px;
        min-height: 460px;
        background: Palette.background;
        in property <image> picture;
        in property <Labels> t;
        in property <Screen> s;
        in property <bool> tray-ok: true;
        in property <string> notice;
        in property <[ServerRow]> servers;
        in property <string> servers-hint;
        in property <string> servers-summary;
        in property <Settings> settings;
        in property <[Fact]> facts;
        in property <int> language-index;
        // 0 — нет, 1 — сводка подписки, 2 — «Как подключаться?», 3 — «Что идёт через Crown».
        in property <int> step;
        in property <bool> first-import;
        in property <[Fact]> summary;
        in property <Method> method;
        in-out property <int> page;
        in-out property <bool> adding;
        in-out property <string> draft;
        callback command(string);
        callback submit(string);
        callback toggle-language();
        callback select-server(string);
        callback set-language(int);
        callback onboarding(string);
        forward-focus: keys;

        keys := FocusScope {
            key-pressed(ev) => {
                if ev.modifiers.control && (ev.text == "q" || ev.text == "Q") { root.command("quit"); return accept; }
                if ev.text == Key.Escape {
                    if root.s.pending != "" { root.command("cancel"); return accept; }
                    if root.step > 0 { root.onboarding("close"); return accept; }
                    if root.adding { root.adding = false; return accept; }
                }
                if ev.modifiers.control && root.s.pending == "" && root.step == 0 {
                    if ev.text == "1" { root.page = 0; return accept; }
                    if ev.text == "2" { root.page = 1; return accept; }
                    if ev.text == "3" { root.page = 2; return accept; }
                }
                return reject;
            }

            VerticalLayout {
                // Предупреждения над всем окном, в том числе над знакомством.
                if !root.tray-ok: Rectangle {
                    vertical-stretch: 0;
                    background: #b0285a22;
                    HorizontalLayout {
                        padding: 10px;
                        padding-left: 16px;
                        spacing: 12px;
                        Text {
                            text: root.t.no-tray; wrap: word-wrap; color: Palette.foreground; font-size: 13px;
                            vertical-alignment: center; horizontal-stretch: 1;
                        }
                        Button { text: root.t.quit; clicked => { root.command("quit"); } }
                    }
                }
                if root.notice != "": Rectangle {
                    vertical-stretch: 0;
                    background: #c4233a26;
                    HorizontalLayout {
                        padding: 12px;
                        padding-left: 16px;
                        Text {
                            text: root.notice; wrap: word-wrap; color: Palette.foreground; font-size: 14px;
                            accessible-live-region: polite;
                        }
                    }
                }

                if root.step < 2: HorizontalLayout {
                    vertical-stretch: 1;

                    // Боковая панель: одинаковая высота и положение на всех разделах.
                    Rectangle {
                        width: 196px;
                        background: Palette.alternate-background;
                        VerticalLayout {
                            padding: 14px;
                            spacing: 4px;
                            HorizontalLayout {
                                spacing: 10px;
                                padding-left: 4px;
                                padding-bottom: 14px;
                                accessible-role: none;
                                VerticalLayout {
                                    alignment: center;
                                    Image { source: root.picture; width: 26px; height: 26px; accessible-role: none; }
                                }
                                Text {
                                    text: "Crown"; font-size: 20px; font-weight: 700; color: Palette.foreground;
                                    vertical-alignment: center; horizontal-stretch: 1;
                                }
                            }
                            VerticalLayout {
                                spacing: 4px;
                                accessible-role: list;
                                accessible-label: root.t.nav;
                                NavButton { text: root.t.home; current: root.page == 0; current-label: root.t.current; clicked => { root.page = 0; } }
                                NavButton { text: root.t.servers; current: root.page == 1; current-label: root.t.current; clicked => { root.page = 1; } }
                                NavButton { text: root.t.settings; current: root.page == 2; current-label: root.t.current; clicked => { root.page = 2; } }
                            }
                            Rectangle { vertical-stretch: 1; }
                            Text {
                                text: root.s.heading; font-size: 12px; color: Palette.foreground; opacity: 0.72;
                                wrap: word-wrap; accessible-role: none;
                            }
                            Button {
                                text: root.t.language;
                                accessible-label: root.t.language-switch;
                                clicked => { root.toggle-language(); }
                            }
                        }
                    }

                    VerticalLayout {
                        horizontal-stretch: 1;
                        padding: 24px;
                        padding-bottom: 20px;

                        // Без прокрутки: в ScrollView появление ошибки сверху сдвигало содержимое и прятало её.
                        if root.page == 0 && root.s.welcome: VerticalLayout {
                            spacing: 12px;
                            alignment: start;
                            HorizontalLayout {
                                alignment: start;
                                Rectangle {
                                    width: 64px; height: 64px; border-radius: 20px;
                                    background: Palette.alternate-background;
                                    Image { source: root.picture; width: 40px; height: 40px; accessible-role: none; }
                                }
                            }
                            Title { text: root.t.welcome-title; accessible-live-region: polite; }
                            Body { text: root.t.welcome-body; }
                            if root.s.error != "": Rectangle {
                                vertical-stretch: 0;
                                background: #c4233a30; border-radius: 8px; border-width: 1px; border-color: #c4233a;
                                HorizontalLayout {
                                    padding: 12px;
                                    Body { text: root.s.error; accessible-live-region: polite; }
                                }
                            }
                            Card {
                                VerticalLayout {
                                    padding: 16px;
                                    spacing: 10px;
                                    Section { text: root.t.url-label; }
                                    welcome-url := LineEdit {
                                        text <=> root.draft;
                                        placeholder-text: "https://…";
                                        accessible-label: root.t.url-label;
                                        enabled: root.s.can-add;
                                        init => { self.focus(); }
                                        accepted => { root.submit(root.draft); }
                                    }
                                    HorizontalLayout {
                                        alignment: end;
                                        Button {
                                            text: root.t.import; primary: true;
                                            enabled: root.draft != "" && root.s.can-add;
                                            clicked => { root.submit(root.draft); }
                                        }
                                    }
                                    Muted { text: root.t.stand-note; }
                                }
                            }
                            Section { text: root.t.where-title; }
                            Body { text: root.t.where-body; }
                        }

                        if root.page == 0 && !root.s.welcome && !root.adding: VerticalLayout {
                            spacing: 12px;
                            Text {
                                text: root.s.heading; font-size: 30px; font-weight: 600; color: Palette.foreground;
                                wrap: word-wrap; accessible-role: text; accessible-live-region: polite;
                            }
                            if root.s.detail != "": Muted { text: root.s.detail; font-size: 14px; }
                            if root.s.error != "": Rectangle {
                                vertical-stretch: 0;
                                background: #c4233a30; border-radius: 8px; border-width: 1px; border-color: #c4233a;
                                HorizontalLayout {
                                    padding: 12px;
                                    Body { text: root.s.error; accessible-role: text; accessible-live-region: polite; }
                                }
                            }
                            if root.s.server != "" || root.s.group != "": Card {
                                VerticalLayout {
                                    padding: 16px;
                                    spacing: 8px;
                                    if root.s.group != "": Row { label: root.t.group; value: root.s.group; }
                                    if root.s.server != "": Row { label: root.t.server; value: root.s.server; }
                                    if root.s.stats: Row { label: root.t.elapsed; value: root.s.elapsed; }
                                    if root.s.stats: Row { label: root.t.down; value: root.s.down; }
                                    if root.s.stats: Row { label: root.t.up; value: root.s.up; }
                                    if root.s.stats && root.s.proxy != "": Row { label: root.t.proxy; value: root.s.proxy; }
                                }
                            }
                            Rectangle { height: 4px; }
                            Button {
                                text: root.s.cta-label; primary: true; enabled: root.s.cta-enabled;
                                height: 44px;
                                clicked => { root.command("cta"); }
                            }
                            HorizontalLayout {
                                spacing: 10px;
                                alignment: start;
                                if root.s.server != "": Button { text: root.t.change-server; clicked => { root.page = 1; } }
                                if root.s.can-add: Button { text: root.t.add; clicked => { root.adding = true; } }
                            }
                            Rectangle { vertical-stretch: 1; }
                        }

                        if root.page == 0 && !root.s.welcome && root.adding: VerticalLayout {
                            spacing: 12px;
                            Title { text: root.t.add-title; }
                            Body { text: root.t.url-label; }
                            url := LineEdit {
                                text <=> root.draft;
                                placeholder-text: "https://…";
                                accessible-label: root.t.url-label;
                                init => { self.focus(); }
                                accepted => { root.submit(root.draft); }
                            }
                            Muted { text: root.t.stand-note; }
                            HorizontalLayout {
                                spacing: 10px;
                                alignment: start;
                                Button { text: root.t.back; clicked => { root.adding = false; } }
                                Button {
                                    text: root.t.import; primary: true; enabled: root.draft != "" && root.s.can-add;
                                    clicked => { root.submit(root.draft); }
                                }
                            }
                            Rectangle { vertical-stretch: 1; }
                        }

                        if root.page == 1: VerticalLayout {
                            spacing: 10px;
                            Title { text: root.t.servers; }
                            if root.s.group != "": Row { label: root.t.group; value: root.s.group; }
                            Muted { text: root.servers-summary; accessible-live-region: polite; }
                            if root.servers-hint != "": Body { text: root.servers-hint; accessible-live-region: polite; }
                            Card {
                                vertical-stretch: 1;
                                ListView {
                                    accessible-label: root.t.servers;
                                    for row in root.servers: ServerLine {
                                        item: row;
                                        choose: root.t.choose;
                                        select(id) => { root.select-server(id); }
                                    }
                                }
                            }
                        }

                        if root.page == 2: ScrollView {
                            VerticalLayout {
                                spacing: 10px;
                                alignment: start;
                                padding-right: 16px;
                                Title { text: root.t.settings; }
                                Section { text: root.t.language-title; }
                                ComboBox {
                                    model: ["Русский", "English"];
                                    current-index: root.language-index;
                                    accessible-label: root.t.language-title;
                                    selected => { root.set-language(self.current-index); }
                                }
                                if root.settings.method != "": Section { text: root.t.connection; }
                                if root.settings.method != "": Row { label: root.t.method; value: root.settings.method; }
                                if root.settings.address != "": HorizontalLayout {
                                    spacing: 12px;
                                    Text { text: root.t.address; color: Palette.foreground; opacity: 0.72; font-size: 14px;
                                           width: 140px; wrap: word-wrap; vertical-alignment: center; }
                                    LineEdit { text: root.settings.address; read-only: true; horizontal-stretch: 1;
                                               accessible-label: root.t.address; }
                                }
                                if root.settings.scope != "": Muted { text: root.settings.scope; }
                                if root.settings.permissions != "": Section { text: root.t.permissions; }
                                if root.settings.permissions != "": Muted { text: root.settings.permissions; }
                                Section { text: root.t.about; }
                                for fact in root.facts: Row { label: fact.label; value: fact.value; }
                            }
                        }
                    }
                }

                // Знакомство на всё окно, как в макете: без боковой панели.
                if root.step >= 2: ScrollView {
                    vertical-stretch: 1;
                    HorizontalLayout {
                        alignment: center;
                        padding: 32px;
                        VerticalLayout {
                            max-width: 620px;
                            spacing: 12px;
                            alignment: start;
                            Muted { text: root.step == 2 ? root.t.step-method : root.t.step-traffic; }
                            Title {
                                text: root.step == 2 ? root.t.method-title : root.t.traffic-title;
                                accessible-live-region: polite;
                            }
                            if root.step == 2: Body { text: root.t.method-body; }
                            if root.step == 2: Card {
                                border-color: Palette.accent-background;
                                border-width: 2px;
                                VerticalLayout {
                                    padding: 16px;
                                    spacing: 8px;
                                    accessible-role: groupbox;
                                    accessible-label: root.method.title;
                                    Section { text: "◉ " + root.method.title; accessible-label: root.method.title; }
                                    Body { text: root.method.summary; }
                                    for pro in root.method.pros: Bullet { mark: "✓"; prefix: root.t.plus; body: pro; }
                                    for con in root.method.cons: Bullet { mark: "–"; prefix: root.t.minus; body: con; }
                                }
                            }
                            if root.step == 3: Body { text: root.t.traffic-body; }
                            if root.step == 3 && root.settings.address != "": LineEdit {
                                text: root.settings.address; read-only: true; accessible-label: root.t.address;
                            }
                            if root.step == 3 && root.settings.scope != "": Body { text: root.settings.scope; }
                            if root.step == 3 && root.settings.permissions != "": Muted { text: root.settings.permissions; }
                            HorizontalLayout {
                                spacing: 10px;
                                alignment: end;
                                padding-top: 8px;
                                if root.step == 3: Button { text: root.t.back; clicked => { root.onboarding("back"); } }
                                Button {
                                    text: root.step == 2 ? root.t.next : root.t.done;
                                    primary: true;
                                    init => { self.focus(); }
                                    clicked => { root.onboarding("next"); }
                                }
                            }
                        }
                    }
                }
            }

            if root.step == 1 && root.s.pending == "": Modal {
                label: root.first-import ? root.t.added-title : root.t.updated-title;
                Text {
                    text: root.first-import ? root.t.added-title : root.t.updated-title;
                    font-size: 20px; font-weight: 600; color: Palette.foreground; wrap: word-wrap;
                    accessible-live-region: polite;
                }
                for fact in root.summary: Row { label: fact.label; value: fact.value; }
                Body { text: root.first-import ? root.t.added-next : root.t.updated-body; }
                HorizontalLayout {
                    alignment: end;
                    Button {
                        text: root.first-import ? root.t.next : root.t.done;
                        primary: true;
                        init => { self.focus(); }
                        clicked => { root.onboarding("next"); }
                    }
                }
            }

            if root.s.pending != "": Modal {
                label: root.t.confirm-title;
                Text {
                    text: root.t.confirm-title; font-size: 20px; font-weight: 600; color: Palette.foreground;
                    wrap: word-wrap; accessible-live-region: polite;
                }
                Body { text: root.t.confirm-body; }
                Text { text: root.s.pending; wrap: word-wrap; color: Palette.foreground; font-size: 16px; font-weight: 600; }
                Muted { text: root.t.confirm-trust; }
                HorizontalLayout {
                    spacing: 10px;
                    alignment: end;
                    Button {
                        text: root.t.cancel;
                        init => { self.focus(); }
                        clicked => { root.command("cancel"); }
                    }
                    Button { text: root.t.confirm; primary: true; clicked => { root.command("confirm"); } }
                }
            }
        }
    }
}

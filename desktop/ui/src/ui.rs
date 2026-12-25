//! Разметка окна и Трея. Оба посылают одни и те же имена команд в `command`.
//! Состояние приходит только из Go через свойство `s`.
slint::slint! {
    #[edition = "1.19"]
    import { Button, LineEdit, Palette, ListView, ScrollView, ComboBox } from "std-widgets.slint";

    export struct Labels {
        add: string, add-title: string, url-label: string, import: string, back: string,
        server: string, group: string, elapsed: string, down: string, up: string, proxy: string,
        confirm-title: string, confirm-body: string, confirm: string, cancel: string,
        language: string, quit: string, no-tray: string,
        nav: string, home: string, servers: string, settings: string, choose: string,
        language-title: string, connection: string, method: string, address: string,
        permissions: string, about: string, current: string,
    }

    export struct ServerRow { id: string, name: string, note: string, selected: bool, selectable: bool }
    export struct Fact { label: string, value: string }
    export struct Settings { method: string, address: string, scope: string, permissions: string }

    export struct Screen {
        heading: string, detail: string, error: string,
        cta-label: string, cta-enabled: bool,
        server: string, group: string,
        stats: bool, elapsed: string, down: string, up: string, proxy: string,
        can-add: bool, pending: string,
    }

    component Section inherits Text {
        font-size: 17px; font-weight: 600; color: Palette.foreground; accessible-role: text;
    }

    component Card inherits Rectangle {
        background: Palette.alternate-background; border-radius: 10px;
    }

    component NavButton inherits Button {
        in property <bool> current;
        in property <string> current-label;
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
            spacing: 12px;
            VerticalLayout {
                horizontal-stretch: 1;
                alignment: center;
                accessible-role: text;
                accessible-label: root.item.note == "" ? root.item.name : root.item.name + ". " + root.item.note;
                Text { text: root.item.name; color: Palette.foreground; font-size: 15px; overflow: elide;
                       font-weight: root.item.selected ? 600 : 400; }
                if root.item.note != "": Text { text: root.item.note; color: Palette.foreground; opacity: 0.7;
                       font-size: 12px; wrap: word-wrap; }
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

    component Row inherits HorizontalLayout {
        in property <string> label;
        in property <string> value;
        spacing: 12px;
        accessible-role: text;
        accessible-label: label + ": " + value;
        Text { text: root.label; color: Palette.foreground; opacity: 0.75; font-size: 14px; min-width: 130px; vertical-alignment: center; }
        Text { text: root.value; color: Palette.foreground; font-size: 15px; horizontal-stretch: 1; overflow: elide; vertical-alignment: center; }
    }

    export component CrownTray inherits SystemTrayIcon {
        in property <image> picture;
        in property <string> tip;
        in property <string> window-label;
        in property <string> window-action;
        in property <string> cta-label;
        in property <bool> cta-enabled;
        in property <string> quit-label;
        callback command(string);
        icon: picture;
        tooltip: tip;
        clicked => { root.command("show"); }
        Menu {
            MenuItem { title: root.window-label; activated => { root.command(root.window-action); } }
            MenuItem { title: root.cta-label; enabled: root.cta-enabled; activated => { root.command("cta"); } }
            MenuSeparator {}
            MenuItem { title: root.quit-label; activated => { root.command("quit"); } }
        }
    }

    export component CrownWindow inherits Window {
        title: "Crown";
        icon: root.picture;
        preferred-width: 720px;
        preferred-height: 620px;
        min-width: 560px;
        min-height: 440px;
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
        in-out property <int> page;
        in-out property <bool> adding;
        in-out property <string> draft;
        callback command(string);
        callback submit(string);
        callback toggle-language();
        callback select-server(string);
        callback set-language(int);
        forward-focus: keys;

        keys := FocusScope {
            key-pressed(ev) => {
                if ev.text == Key.Escape {
                    if root.s.pending != "" { root.command("cancel"); return accept; }
                    if root.adding { root.adding = false; return accept; }
                }
                if ev.modifiers.control && root.s.pending == "" {
                    if ev.text == "1" { root.page = 0; return accept; }
                    if ev.text == "2" { root.page = 1; return accept; }
                    if ev.text == "3" { root.page = 2; return accept; }
                }
                return reject;
            }

            VerticalLayout {
                padding: 20px;
                spacing: 14px;

                HorizontalLayout {
                    spacing: 8px;
                    Text {
                        text: "Crown"; font-size: 22px; font-weight: 700; color: Palette.foreground;
                        vertical-alignment: center; horizontal-stretch: 1;
                    }
                    Button { text: root.t.language; clicked => { root.toggle-language(); } }
                    Button { text: root.t.quit; clicked => { root.command("quit"); } }
                }

                if !root.tray-ok: Text {
                    text: root.t.no-tray; wrap: word-wrap; color: Palette.foreground; font-size: 13px;
                }

                if root.notice != "": Rectangle {
                    background: #b01f5026; border-radius: 8px;
                    VerticalLayout {
                        padding: 12px;
                        Text {
                            text: root.notice; wrap: word-wrap; color: Palette.foreground; font-size: 14px;
                            accessible-live-region: polite;
                        }
                    }
                }

                HorizontalLayout {
                    spacing: 16px;
                    VerticalLayout {
                        spacing: 8px;
                        alignment: start;
                        width: 150px;
                        accessible-role: list;
                        accessible-label: root.t.nav;
                        NavButton { text: root.t.home; current: root.page == 0; current-label: root.t.current; clicked => { root.page = 0; } }
                        NavButton { text: root.t.servers; current: root.page == 1; current-label: root.t.current; clicked => { root.page = 1; } }
                        NavButton { text: root.t.settings; current: root.page == 2; current-label: root.t.current; clicked => { root.page = 2; } }
                    }
                    VerticalLayout {
                        horizontal-stretch: 1;
                    if root.page == 0 && !root.adding: VerticalLayout {
                        spacing: 12px;
                        Text {
                            text: root.s.heading; font-size: 28px; font-weight: 600; color: Palette.foreground;
                            wrap: word-wrap; accessible-role: text; accessible-live-region: polite;
                        }
                        if root.s.detail != "": Text {
                            text: root.s.detail; wrap: word-wrap; color: Palette.foreground; font-size: 14px;
                        }
                        if root.s.error != "": Rectangle {
                            background: #c4233a30; border-radius: 8px; border-width: 1px; border-color: #c4233a;
                            VerticalLayout {
                                padding: 12px;
                                Text {
                                    text: root.s.error; wrap: word-wrap; color: Palette.foreground; font-size: 14px;
                                    accessible-role: text; accessible-live-region: polite;
                                }
                            }
                        }
                        if root.s.group != "": Row { label: root.t.group; value: root.s.group; }
                        if root.s.server != "": Row { label: root.t.server; value: root.s.server; }
                        if root.s.stats: Row { label: root.t.elapsed; value: root.s.elapsed; }
                        if root.s.stats: Row { label: root.t.down; value: root.s.down; }
                        if root.s.stats: Row { label: root.t.up; value: root.s.up; }
                        if root.s.stats && root.s.proxy != "": Row { label: root.t.proxy; value: root.s.proxy; }
                        Rectangle { height: 8px; }
                        Button {
                            text: root.s.cta-label; primary: true; enabled: root.s.cta-enabled;
                            height: 44px;
                            clicked => { root.command("cta"); }
                        }
                        if root.s.can-add && root.s.server != "": Button {
                            text: root.t.add;
                            clicked => { root.adding = true; }
                        }
                        Rectangle { vertical-stretch: 1; }
                    }

                    if root.page == 0 && root.adding: VerticalLayout {
                        spacing: 12px;
                        Text { text: root.t.add-title; font-size: 24px; color: Palette.foreground; }
                        Text { text: root.t.url-label; color: Palette.foreground; font-size: 14px; }
                        url := LineEdit {
                            text <=> root.draft;
                            placeholder-text: "https://…";
                            accessible-label: root.t.url-label;
                            init => { self.focus(); }
                            accepted => { root.submit(root.draft); }
                        }
                        HorizontalLayout {
                            spacing: 10px;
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
                            Text { text: root.t.servers; font-size: 26px; font-weight: 600; color: Palette.foreground; }
                            if root.s.group != "": Row { label: root.t.group; value: root.s.group; }
                            Text { text: root.servers-summary; color: Palette.foreground; opacity: 0.75; font-size: 13px;
                                   accessible-live-region: polite; }
                            if root.servers-hint != "": Text {
                                text: root.servers-hint; wrap: word-wrap; color: Palette.foreground; font-size: 14px;
                                accessible-live-region: polite;
                            }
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
                                Text { text: root.t.settings; font-size: 26px; font-weight: 600; color: Palette.foreground; }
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
                                    Text { text: root.t.address; color: Palette.foreground; opacity: 0.75; font-size: 14px;
                                           min-width: 130px; vertical-alignment: center; }
                                    LineEdit { text: root.settings.address; read-only: true; horizontal-stretch: 1;
                                               accessible-label: root.t.address; }
                                }
                                if root.settings.scope != "": Text { text: root.settings.scope; wrap: word-wrap;
                                    color: Palette.foreground; font-size: 13px; }
                                if root.settings.permissions != "": Section { text: root.t.permissions; }
                                if root.settings.permissions != "": Text { text: root.settings.permissions; wrap: word-wrap;
                                    color: Palette.foreground; font-size: 13px; }
                                Section { text: root.t.about; }
                                for fact in root.facts: Row { label: fact.label; value: fact.value; }
                            }
                        }
                    }
                }
            }

            if root.s.pending != "": Rectangle {
                width: 100%;
                height: 100%;
                background: #00000099;
                TouchArea {}
                dialog := Rectangle {
                    width: min(parent.width - 40px, 440px);
                    height: body.preferred-height;
                    x: (parent.width - self.width) / 2;
                    y: (parent.height - self.height) / 2;
                    background: Palette.background;
                    border-radius: 12px;
                    accessible-role: groupbox;
                    accessible-label: root.t.confirm-title;
                    body := VerticalLayout {
                        padding: 20px;
                        spacing: 12px;
                        Text {
                            text: root.t.confirm-title; font-size: 20px; font-weight: 600; color: Palette.foreground;
                            wrap: word-wrap; accessible-live-region: polite;
                        }
                        Text { text: root.t.confirm-body; wrap: word-wrap; color: Palette.foreground; font-size: 14px; }
                        Text { text: root.s.pending; wrap: word-wrap; color: Palette.foreground; font-size: 16px; font-weight: 600; }
                        HorizontalLayout {
                            spacing: 10px;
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
    }
}

//! Разметка окна и Трея. Оба посылают одни и те же имена команд в `command`.
//! Состояние приходит только из Go через свойство `s`.
slint::slint! {
    #[edition = "1.19"]
    import { Button, LineEdit, Palette } from "std-widgets.slint";

    export struct Labels {
        add: string, add-title: string, url-label: string, import: string, back: string,
        server: string, group: string, elapsed: string, down: string, up: string, proxy: string,
        confirm-title: string, confirm-body: string, confirm: string, cancel: string,
        language: string, quit: string, no-tray: string,
    }

    export struct Screen {
        heading: string, detail: string, error: string,
        cta-label: string, cta-enabled: bool,
        server: string, group: string,
        stats: bool, elapsed: string, down: string, up: string, proxy: string,
        can-add: bool, pending: string,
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
        preferred-width: 520px;
        preferred-height: 600px;
        min-width: 360px;
        min-height: 440px;
        background: Palette.background;
        in property <image> picture;
        in property <Labels> t;
        in property <Screen> s;
        in property <bool> tray-ok: true;
        in property <string> notice;
        in-out property <bool> adding;
        in-out property <string> draft;
        callback command(string);
        callback submit(string);
        callback toggle-language();
        forward-focus: keys;

        keys := FocusScope {
            key-pressed(ev) => {
                if ev.text == Key.Escape {
                    if root.s.pending != "" { root.command("cancel"); return accept; }
                    if root.adding { root.adding = false; return accept; }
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

                if !root.adding: VerticalLayout {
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

                if root.adding: VerticalLayout {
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

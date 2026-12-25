#![cfg_attr(target_os = "windows", windows_subsystem = "windows")]
use crown_model::{Action as A, COUNT, Page, Snapshot, flag, script, trace};
use slint::{ComponentHandle, ModelRc, Rgba8Pixel, SharedPixelBuffer, SharedString, VecModel};
use std::cell::RefCell;

slint::slint! {
    #[edition = "1.19"]
    import { LineEdit, ListView } from "std-widgets.slint";

    component Tile inherits Rectangle {
        in property <string> label;
        in property <string> caption;
        in property <color> ink;
        in property <color> surface;
        in property <color> muted;
        callback pressed();
        height: caption=="" ? 42px : 78px;
        background: area.has-hover ? surface.darker(0.08) : surface;
        border-radius: 9px;
        accessible-role: button;
        accessible-label: caption=="" ? label : caption+" "+label;
        accessible-action-default => {root.pressed();}
        border-color: #b01f50;
        border-width: focus.has-focus ? 2px : 0px;
        VerticalLayout {
            padding-left: 14px; padding-right: 6px; alignment: center; spacing: 5px;
            if caption!="": Text { text:root.caption; font-size:14px; color:root.muted; }
            Text { text:root.label; font-size:root.caption=="" ? 15px : 17px; color:root.ink; overflow:elide; }
        }
        focus:=FocusScope {
            key-pressed(ev)=>{if ev.text==Key.Return || ev.text==" " {root.pressed();return accept;} return reject;}
        }
        area:=TouchArea { mouse-cursor:pointer; clicked=>{focus.focus();root.pressed();} }
    }

    export component LabTray inherits SystemTrayIcon {
        in property <image> picture;
        in property <string> cta;
        in property <string> server;
        in property <string> mode;
        in property <bool> en;
        callback dispatch(string);
        icon: picture;
        tooltip:"Crown · UI lab";
        clicked=>{root.dispatch("show");}
        Menu {
            MenuItem { title: root.en ? "Show Crown":"Открыть Crown"; activated=>{root.dispatch("show");} }
            MenuItem { title: root.cta; activated=>{root.dispatch("toggle");} }
            Menu { title: root.en ? "Connection":"Подключение";
            MenuItem { title: (root.en ? "Next · ":"Следующий · ")+root.server; activated=>{root.dispatch("server");} }
            MenuItem { title: (root.en ? "Mode · ":"Режим · ")+root.mode; activated=>{root.dispatch("mode");} }
            }
            MenuItem { title: root.en ? "Quit":"Выйти"; activated=>{root.dispatch("quit");} }
        }
    }

    export component Lab inherits Window {
        title:"Crown · Slint";
        preferred-width: narrow ? 630px : 980px;
        preferred-height:650px;
        in property <bool> narrow;
        in property <bool> dark;
        in property <bool> en;
        in property <int> page;
        in property <string> heading;
        in property <string> method;
        in property <string> info;
        in property <string> cta;
        in property <string> server;
        in property <string> mode;
        in property <[string]> servers;
        in-out property <string> draft;
        callback dispatch(string);
        callback select(int);
        property <color> paper:dark ? #282830 : #ffffff;
        property <color> fg:dark ? #f5eff6 : #161b33;
        property <color> muted:dark ? #c0bbcd : #5d637c;
        property <color> active:dark ? #50253b : #fae5ee;
        background:dark ? #19191f : #f6f6fb;
        forward-focus: keys;
        keys:=FocusScope {
            key-pressed(ev)=>{if ev.text==Key.Escape {root.dispatch("home");return accept;}return reject;}
            HorizontalLayout {
                if root.page!=2: Rectangle {
                    width:root.narrow ? 152px:195px; background:root.paper;
                    VerticalLayout {
                        padding:14px;spacing:10px;
                        Text {text:"Crown";font-size:23px;color:root.fg; height:32px;}
                        Tile {label:root.en?"Home":"Главная";ink:root.fg;surface:root.page==0?root.active:root.paper;pressed=>{root.dispatch("home");}}
                        Tile {label:root.en?"Servers":"Серверы";ink:root.fg;surface:root.page==1?root.active:root.paper;pressed=>{root.dispatch("list");}}
                        Tile {label:root.en?"+  Add":"+  Добавить";ink:root.fg;surface:root.page==2?root.active:root.paper;pressed=>{root.dispatch("add");}}
                        Rectangle {vertical-stretch:1;}
                        Tile {label:"RU / EN";ink:root.fg;surface:root.paper;pressed=>{root.dispatch("lang");}}
                        Tile {label:root.en?"Theme":"Тема";ink:root.fg;surface:root.paper;pressed=>{root.dispatch("theme");}}
                        Tile {label:root.en?"Quit":"Выход";ink:root.fg;surface:root.paper;pressed=>{root.dispatch("quit");}}
                    }
                }
                Rectangle {horizontal-stretch:1;
                    if root.page==0: VerticalLayout {
                        padding:24px;spacing:12px;
                        HorizontalLayout {
                            Text {text:root.heading;accessible-live-region:polite;color:root.fg;font-size:26px;vertical-alignment:center;overflow:elide;}
                            Tile {width:145px;ink:white;surface:#b01f50;label:root.cta;pressed=>{root.dispatch("toggle");}}
                        }
                        Text {text:root.info;color:root.muted;font-size:15px;wrap:word-wrap;}
                        Text {height:35px;vertical-alignment:bottom;color:root.fg;text:root.en?"Connection settings":"Настройки подключения";font-size:16px;}
                        Tile {ink:root.fg;surface:root.paper;muted:root.muted;caption:root.en?"Server":"Сервер";label:root.server;pressed=>{root.dispatch("list");}}
                        Tile {ink:root.fg;surface:root.paper;muted:root.muted;caption:root.en?"Connection method":"Способ подключения";label:root.method;pressed=>{root.dispatch("method");}}
                        Tile {ink:root.fg;surface:root.paper;muted:root.muted;caption:root.en?"Traffic through VPN":"Что идёт через VPN";label:root.mode;pressed=>{root.dispatch("mode");}}
                        Text {height:35px;vertical-alignment:bottom;color:root.fg;text:root.en?"Quick access":"Быстрый доступ";font-size:16px;}
                        HorizontalLayout {spacing:8px;
                            Tile {ink:root.fg;surface:root.paper;label:root.en?"Error":"Ошибка";pressed=>{root.dispatch("error");}}
                            Tile {ink:root.fg;surface:root.paper;label:root.en?"Lose service":"Потеря связи";pressed=>{root.dispatch("lost");}}
                            Tile {ink:root.fg;surface:root.paper;label:root.en?"Restore":"Восстановить";pressed=>{root.dispatch("restore");}}
                        }
                        Rectangle {vertical-stretch:1;}
                    }
                    if root.page==1: VerticalLayout {
                        padding:24px;spacing:10px;
                        Text {text:(root.en?"Servers":"Серверы")+"  ·  "+root.servers.length;color:root.fg;font-size:24px;}
                        ListView {for name[i] in root.servers: Tile {label:name;ink:root.fg;surface:root.paper;pressed=>{root.select(i);}}}
                    }
                    if root.page==2: VerticalLayout {
                        width:min(parent.width,560px);x:(parent.width - self.width)/2;
                        padding:24px;spacing:14px;
                        Text {text:root.en?"+  Add":"+  Добавить";color:root.fg;font-size:24px;}
                        Text {text:root.en?"Test server name":"Имя тестового сервера";color:root.fg;}
                        LineEdit { init=>{self.focus();} text<=>root.draft;placeholder-text:"…";accepted=>{root.dispatch("confirm");} }
                        HorizontalLayout {spacing:10px;
                            Tile {label:root.en?"Cancel":"Отменить";ink:root.fg;surface:root.paper;pressed=>{root.dispatch("home");}}
                            Tile {label:root.en?"Save":"Сохранить";ink:root.fg;surface:root.paper;pressed=>{root.dispatch("confirm");}}
                        }
                        Rectangle {vertical-stretch:1;}
                    }
                }
            }
        }
    }
}

struct State {
    data: Snapshot,
    ui: Lab,
    tray: LabTray,
    opened: bool,
}
thread_local! { static STATE:RefCell<Option<State>>=const{RefCell::new(None)}; }
fn send(a: A) {
    let _ = slint::invoke_from_event_loop(move || apply(a));
}
fn apply(a: A) {
    STATE.with_borrow_mut(|state| {
        let State {
            data: s,
            ui,
            tray,
            opened,
        } = state.as_mut().unwrap();
        if a == A::Quit || a == A::Hide && !s.tray {
            slint::quit_event_loop().unwrap();
            return;
        }
        if a == A::TrayLost {
            let _ = tray.hide();
        }
        if a == A::Confirm {
            s.draft = ui.get_draft().to_string()
        }
        if a == A::Add {
            ui.set_draft("".into())
        }
        let hidden = s.hidden;
        s.apply(a, send);
        ui.set_en(s.en);
        ui.set_dark(s.dark);
        ui.set_page(match s.page {
            Page::Home => 0,
            Page::Servers => 1,
            Page::Add => 2,
        });
        ui.set_info(s.info().into());
        ui.set_heading(s.heading().into());
        ui.set_cta(s.cta().into());
        ui.set_method(s.method().into());
        ui.set_server(s.selected().into());
        ui.set_mode(s.mode_name().into());
        if matches!(a, A::Init | A::Language) {
            let names: Vec<SharedString> = (0..COUNT).map(|i| s.name(i).into()).collect();
            ui.set_servers(ModelRc::new(VecModel::from(names)));
        }
        tray.set_cta(ui.get_cta());
        tray.set_server(ui.get_server());
        tray.set_mode(ui.get_mode());
        tray.set_en(s.en);
        if a == A::Init
            && s.tray
            && let Err(e) = tray.show()
        {
            trace(&format!("tray unavailable {e}"));
            s.hidden = false;
            s.tray = false;
        }
        if !s.hidden && (hidden || matches!(a, A::Init | A::Show)) {
            ui.show().unwrap();
            // The first X11 show after a hidden startup can use the minimum layout size.
            // Set the design size once, never overwrite a later user resize.
            if cfg!(target_os = "linux") && !*opened && hidden {
                let width = if ui.get_narrow() { 630.0 } else { 980.0 };
                ui.window().set_size(slint::LogicalSize::new(width, 650.0));
            }
            *opened = true;
            trace("window-open")
        }
        if s.hidden && !hidden {
            ui.hide().unwrap()
        }
    })
}
fn main() -> Result<(), slint::PlatformError> {
    let ui = Lab::new()?;
    let tray = LabTray::new()?;
    ui.set_narrow(flag("--narrow"));
    tray.set_picture(slint::Image::from_rgba8(
        SharedPixelBuffer::<Rgba8Pixel>::clone_from_slice(&crown_model::icon(), 32, 32),
    ));
    ui.on_dispatch(|name| send(A::parse(&name).unwrap()));
    tray.on_dispatch(|name| send(A::parse(&name).unwrap()));
    ui.on_select(|i| send(A::Server(i as usize)));
    ui.window().on_close_requested(|| {
        send(A::Hide);
        slint::CloseRequestResponse::KeepWindowShown
    });
    STATE.with_borrow_mut(|s| {
        *s = Some(State {
            data: Snapshot::launch(send),
            opened: false,
            ui,
            tray,
        })
    });
    #[cfg(target_os = "macos")]
    {
        extern "C" fn reopen() {
            send(A::Show);
        }
        crown_reopen::install(reopen);
    }
    apply(A::Init);
    script(send);
    slint::run_event_loop_until_quit()
}

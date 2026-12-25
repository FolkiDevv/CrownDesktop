//! Наличие хоста Трея. На Linux значок StatusNotifierItem может исчезнуть вместе с панелью.
//! На Windows и macOS значок восстанавливает сама ОС, отслеживать нечего.

/// Событие хоста Трея для UI.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
#[cfg_attr(not(target_os = "linux"), allow(dead_code))]
pub enum HostEvent {
    Lost,
    Back,
}

/// Возвращает, есть ли хост сейчас. Дальнейшие изменения приходят в `notify`.
#[cfg(target_os = "linux")]
pub fn watch(notify: impl Fn(HostEvent) + Send + 'static) -> bool {
    use futures_lite::{StreamExt, future};
    use std::sync::mpsc::{SyncSender, sync_channel};
    use std::time::Duration;
    const WATCHER: &str = "org.kde.StatusNotifierWatcher";

    // Подписаться до запроса свойства, чтобы потеря хоста во время запуска не оставила окно скрытым.
    async fn run(ready: SyncSender<bool>, notify: impl Fn(HostEvent)) -> zbus::Result<()> {
        let bus = zbus::Connection::session().await?;
        let proxy = zbus::Proxy::new(&bus, WATCHER, "/StatusNotifierWatcher", WATCHER).await?;
        let mut owners = proxy.receive_owner_changed().await?;
        let mut lost = proxy
            .receive_signal("StatusNotifierHostUnregistered")
            .await?;
        let mut added = proxy.receive_signal("StatusNotifierHostRegistered").await?;
        let present = proxy
            .get_property::<bool>("IsStatusNotifierHostRegistered")
            .await
            .unwrap_or(false);
        let _ = ready.send(present);
        let mut present = present;
        loop {
            if present {
                // Новый владелец может не знать о нашем значке: сначала вернуть окно.
                future::or(
                    async {
                        owners.next().await;
                    },
                    async {
                        lost.next().await;
                    },
                )
                .await;
                present = false;
                notify(HostEvent::Lost);
            } else {
                future::or(
                    async {
                        while let Some(owner) = owners.next().await {
                            if owner.is_some() {
                                return;
                            }
                        }
                        std::future::pending::<()>().await
                    },
                    async {
                        added.next().await;
                    },
                )
                .await;
                if proxy
                    .get_property::<bool>("IsStatusNotifierHostRegistered")
                    .await
                    .unwrap_or(false)
                {
                    present = true;
                    notify(HostEvent::Back);
                }
            }
        }
    }

    let (ready, result) = sync_channel(1);
    let spawned = std::thread::Builder::new()
        .name("crown-ui-tray".into())
        .spawn(move || {
            let _ = future::block_on(run(ready, notify));
        });
    spawned.is_ok() && result.recv_timeout(Duration::from_secs(1)).unwrap_or(false)
}

#[cfg(not(target_os = "linux"))]
pub fn watch(_notify: impl Fn(HostEvent) + Send + 'static) -> bool {
    true
}

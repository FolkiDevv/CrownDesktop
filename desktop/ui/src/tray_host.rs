//! Наличие хоста Трея. На Linux значок StatusNotifierItem может исчезнуть вместе с панелью.
//! На Windows и macOS значок восстанавливает сама ОС, отслеживать нечего.

/// Событие хоста Трея для UI.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
#[cfg_attr(not(target_os = "linux"), allow(dead_code))]
pub enum HostEvent {
    Lost,
    Back,
}

#[cfg(target_os = "linux")]
#[derive(Clone, Copy, PartialEq, Eq)]
enum Change {
    NoOwner,
    NewOwner,
    Unregistered,
    Registered,
}

#[cfg(target_os = "linux")]
async fn follow(
    ready: std::sync::mpsc::SyncSender<bool>,
    notify: impl Fn(HostEvent),
    mut registered: impl AsyncFnMut() -> bool,
    mut next: impl AsyncFnMut() -> Option<Change>,
) {
    let mut present = registered().await;
    // После таймаута начальный ответ уже некому принять. Вернуть значок через цикл UI.
    if ready.send(present).is_err() && present {
        notify(HostEvent::Back);
    }
    while let Some(change) = next().await {
        // Новый владелец может не знать о старом значке. Сначала вернуть окно.
        if present && change != Change::Registered {
            present = false;
            notify(HostEvent::Lost);
        }
        // Сигналы разных потоков приходят не по порядку. Старая отписка
        // могла прийти уже после регистрации нового хоста.
        if !present && change != Change::NoOwner && registered().await {
            present = true;
            notify(HostEvent::Back);
        }
    }
    // Завершившийся поток нельзя опрашивать повторно или полагаться на его состояние.
    if present {
        notify(HostEvent::Lost);
    }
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
        follow(
            ready,
            notify,
            async || {
                // Не использовать кэш свойства, оставшийся от предыдущего владельца.
                let Ok(current) =
                    zbus::Proxy::new(&bus, WATCHER, "/StatusNotifierWatcher", WATCHER).await
                else {
                    return false;
                };
                current
                    .get_property::<bool>("IsStatusNotifierHostRegistered")
                    .await
                    .unwrap_or(false)
            },
            async || {
                future::or(
                    async {
                        owners.next().await.map(|owner| {
                            if owner.is_some() {
                                Change::NewOwner
                            } else {
                                Change::NoOwner
                            }
                        })
                    },
                    future::or(
                        async { lost.next().await.map(|_| Change::Unregistered) },
                        async { added.next().await.map(|_| Change::Registered) },
                    ),
                )
                .await
            },
        )
        .await;
        Ok(())
    }

    // Без буфера успешная отправка гарантирует, что окно получило ответ до таймаута.
    let (ready, result) = sync_channel(0);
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

#[cfg(all(test, target_os = "linux"))]
mod tests {
    use super::{
        Change::{NewOwner, NoOwner, Registered, Unregistered},
        *,
    };
    use std::cell::RefCell;
    use std::sync::mpsc::sync_channel;

    fn replay(late: bool, checks: &[bool], events: &[Change]) -> Vec<HostEvent> {
        let (ready, result) = sync_channel(usize::from(!late));
        let result = (!late).then_some(result);
        let mut probes = checks.iter().copied();
        let mut signals = events.iter().copied().map(Some).chain([None]);
        let observed = RefCell::new(Vec::new());
        futures_lite::future::block_on(follow(
            ready,
            |event| observed.borrow_mut().push(event),
            async || probes.next().expect("unexpected property query"),
            async || signals.next().expect("polled after stream termination"),
        ));
        if let Some(result) = result {
            assert_eq!(result.try_recv(), Ok(checks[0]));
        }
        assert!(probes.next().is_none() && signals.next().is_none());
        observed.into_inner()
    }

    #[test]
    fn end_of_stream_restores_the_window_once() {
        assert_eq!(replay(false, &[true], &[]), [HostEvent::Lost]);
        assert!(replay(false, &[false], &[]).is_empty());
    }

    #[test]
    fn late_initial_presence_is_reported() {
        assert_eq!(
            replay(true, &[true], &[NoOwner]),
            [HostEvent::Back, HostEvent::Lost]
        );
        assert!(replay(true, &[false], &[]).is_empty());
    }

    #[test]
    fn registration_requires_a_positive_probe_and_duplicates_do_not_toggle() {
        assert_eq!(
            replay(
                false,
                &[false, false, true],
                &[Registered, Registered, Registered, NoOwner, NoOwner]
            ),
            [HostEvent::Back, HostEvent::Lost],
        );
    }

    #[test]
    fn late_unregistration_does_not_strand_the_new_owner() {
        assert_eq!(
            replay(
                false,
                &[true, true, true],
                &[NewOwner, Unregistered, NoOwner]
            ),
            [
                HostEvent::Lost,
                HostEvent::Back,
                HostEvent::Lost,
                HostEvent::Back,
                HostEvent::Lost
            ],
        );
    }

    #[test]
    fn unregistered_host_stays_hidden_until_confirmed_again() {
        assert_eq!(
            replay(false, &[true, false, true], &[Unregistered, Registered]),
            [HostEvent::Lost, HostEvent::Back, HostEvent::Lost],
        );
    }

    #[test]
    fn replacement_invalidates_the_old_icon_even_without_an_intermediate_loss() {
        assert_eq!(
            replay(false, &[true, true, false], &[NewOwner, NewOwner]),
            [HostEvent::Lost, HostEvent::Back, HostEvent::Lost],
        );
    }
}

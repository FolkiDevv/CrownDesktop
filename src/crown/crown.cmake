# Crown's C++ code (ADR 0001): its sources, resources and translation, included once from CMakeLists.txt after the
# Throne target exists. One section per stage 1 task: a task adds files only to its own section, so parallel PRs do not
# touch the same lines. Unity builds (MSVC) batch these files with each other and with Throne's: helpers go in anonymous
# namespaces with names unique across the whole tree.

# ---- #35 Skeleton: the window, the theme, the components, CrownSettings, the interface switch ----
set(CROWN_SOURCES_SKELETON
        src/crown/CheckConfig.h
        src/crown/CheckConfig.cpp
        src/crown/CrownSettings.h
        src/crown/CrownSettings.cpp
        src/crown/ui/CrownUi.h
        src/crown/ui/CrownUi.cpp
        src/crown/ui/NativeTitleBar.h
        src/crown/ui/NativeTitleBar.cpp
        src/crown/ui/NavRail.h
        src/crown/ui/NavRail.cpp
        src/crown/ui/SimpleWindow.h
        src/crown/ui/SimpleWindow.cpp
        src/crown/ui/pages/HomePage.h
        src/crown/ui/pages/HomePage.cpp
        src/crown/ui/pages/Page.h
        src/crown/ui/pages/Page.cpp
        src/crown/ui/pages/SettingsPage.h
        src/crown/ui/pages/SettingsPage.cpp
        src/crown/ui/pages/StubPages.h
        src/crown/ui/pages/StubPages.cpp
        src/crown/ui/theme/SimpleTheme.h
        src/crown/ui/theme/SimpleTheme.cpp
        src/crown/ui/widgets/Buttons.h
        src/crown/ui/widgets/Buttons.cpp
        src/crown/ui/widgets/Card.h
        src/crown/ui/widgets/Card.cpp
        src/crown/ui/widgets/FlowLayout.h
        src/crown/ui/widgets/FlowLayout.cpp
        src/crown/ui/widgets/WrapLines.h
        src/crown/ui/widgets/WrapLines.cpp
        src/crown/ui/widgets/Icons.h
        src/crown/ui/widgets/Icons.cpp
        src/crown/ui/widgets/Overlays.h
        src/crown/ui/widgets/Overlays.cpp
        src/crown/ui/widgets/Pressable.h
        src/crown/ui/widgets/Pressable.cpp
        src/crown/ui/widgets/SettingsRow.h
        src/crown/ui/widgets/SettingsRow.cpp
        src/crown/ui/widgets/Switch.h
        src/crown/ui/widgets/Switch.cpp
)

# ---- #36 Home: the connect button, its states and the problem banner ----
set(CROWN_SOURCES_HOME
        src/crown/connection/ConnectionModel.h
        src/crown/connection/ConnectionModel.cpp
        src/crown/ui/home/ConnectPanel.h
        src/crown/ui/home/ConnectPanel.cpp
        src/crown/ui/home/ModeCard.h
        src/crown/ui/home/ModeCard.cpp
        src/crown/ui/home/ProblemBanner.h
        src/crown/ui/home/ProblemBanner.cpp
        src/crown/ui/home/ServerCard.h
        src/crown/ui/home/ServerCard.cpp
)

# ---- #37 Import: «Добавить», the clipboard, QR codes, files and crown:// links ----
set(CROWN_SOURCES_IMPORT
        src/crown/import/CrownLinks.h
        src/crown/import/CrownLinks.cpp
        src/crown/import/ImportPlan.h
        src/crown/import/ImportPlan.cpp
        src/crown/import/ImportText.h
        src/crown/import/ImportText.cpp
        src/crown/ui/import/Importer.h
        src/crown/ui/import/Importer.cpp
        src/crown/ui/import/ImportViews.h
        src/crown/ui/import/ImportViews.cpp
)

# ---- #38 Settings: the connection method, autostart, the transfer, updates ----
set(CROWN_SOURCES_SETTINGS
        src/crown/connection/LocalProxy.h
        src/crown/connection/LocalProxy.cpp
        src/crown/ui/settings/ConnectionMethod.h
        src/crown/ui/settings/ConnectionMethod.cpp
        src/crown/ui/settings/ProxyAddressRow.h
        src/crown/ui/settings/ProxyAddressRow.cpp
        src/crown/ui/settings/ProxySettings.h
        src/crown/ui/settings/ProxySettings.cpp
        src/crown/ui/settings/SettingsSections.h
        src/crown/ui/settings/SettingsSections.cpp
)

# ---- #39 Advanced mode: the classic interface's screens ----
set(CROWN_SOURCES_ADVANCED
        src/crown/ui/advanced/ClassicScreens.h
        src/crown/ui/advanced/ClassicScreens.cpp
        src/crown/ui/advanced/ConnectionsWindow.h
        src/crown/ui/advanced/ConnectionsWindow.cpp
        src/crown/ui/advanced/LogWindow.h
        src/crown/ui/advanced/LogWindow.cpp
)

# ---- #40 Servers: «Авто», countries, «Мои серверы», «Для белых списков», warm pings ----
set(CROWN_SOURCES_SERVERS
        src/crown/managed/ManagedProfiles.h
        src/crown/managed/ManagedProfiles.cpp
        src/crown/servers/Countries.h
        src/crown/servers/Countries.cpp
        src/crown/servers/CountryFromName.h
        src/crown/servers/CountryFromName.cpp
        src/crown/servers/WhitelistKeywords.h
        src/crown/servers/WhitelistKeywords.cpp
        src/crown/servers/ServerList.h
        src/crown/servers/ServerList.cpp
        src/crown/servers/ServerRounds.h
        src/crown/servers/ServerRounds.cpp
        src/crown/servers/ServerCatalog.h
        src/crown/servers/ServerCatalog.cpp
        src/crown/servers/ServerChoice.h
        src/crown/servers/ServerChoice.cpp
        src/crown/servers/WarmPings.h
        src/crown/servers/WarmPings.cpp
        src/crown/ui/servers/ServerRows.h
        src/crown/ui/servers/ServerRows.cpp
        src/crown/ui/servers/ServersPage.h
        src/crown/ui/servers/ServersPage.cpp
        src/crown/ui/widgets/PopupMenu.h
        src/crown/ui/widgets/PopupMenu.cpp
        src/crown/ui/widgets/PopupPosition.cpp
        src/crown/ui/widgets/TextField.h
        src/crown/ui/widgets/TextField.cpp
)

# ---- #41 Traffic modes: «Умный» and «Белые списки» as managed profiles ----
set(CROWN_SOURCES_MODES
        src/crown/modes/ManagedRoutes.h
        src/crown/modes/ManagedRoutes.cpp
        src/crown/modes/SmartRoute.h
        src/crown/modes/SmartRoute.cpp
        src/crown/modes/TrafficModes.h
        src/crown/modes/TrafficModes.cpp
        src/crown/ui/modes/TrafficModeOption.h
        src/crown/ui/modes/TrafficModeOption.cpp
)

# ---- #163 «Сервисы маршрутизации» and «Свои правила» in the profile of «Умный» ----
# RoutingModel and RuleInput are pure (Qt Core): crown_routing_test builds them alone.
set(CROWN_SOURCES_ROUTING_PURE
        src/crown/routing/RoutingModel.h
        src/crown/routing/RoutingModel.cpp
        src/crown/routing/RuleInput.h
        src/crown/routing/RuleInput.cpp
)
set(CROWN_SOURCES_ROUTING
        ${CROWN_SOURCES_ROUTING_PURE}
        src/crown/routing/RoutingSettings.h
        src/crown/routing/RoutingSettings.cpp
        # #164 the section «Маршрутизация» of the simple interface
        src/crown/ui/routing/RoutingPage.h
        src/crown/ui/routing/RoutingPage.cpp
        src/crown/ui/routing/RoutingDialogs.h
        src/crown/ui/routing/RoutingDialogs.cpp
)

# ---- #166 The onboarding: «Как подключаться?» and «Что идёт через VPN» ----
# Onboarding is pure (Qt Core): crown_onboarding_test builds it alone.
set(CROWN_SOURCES_ONBOARDING_PURE
        src/crown/onboarding/Onboarding.h
        src/crown/onboarding/Onboarding.cpp
)
set(CROWN_SOURCES_ONBOARDING
        ${CROWN_SOURCES_ONBOARDING_PURE}
        src/crown/ui/onboarding/OnboardingPage.h
        src/crown/ui/onboarding/OnboardingPage.cpp
)

# ---- #33 «Авто» through the core: the session, the overlay, the state, the hint outside the whitelist zone ----
set(CROWN_SOURCES_AUTO_MODE
        src/crown/modes/AutoMode.h
        src/crown/modes/AutoMode.cpp
        src/crown/ui/home/WhitelistZoneCard.h
        src/crown/ui/home/WhitelistZoneCard.cpp
        src/crown/ui/home/RoutingNotice.h
        src/crown/ui/home/RoutingNotice.cpp
)

# ---- #42, #45, #169 Tray ----
# The look of the icon, without Qt Widgets (crown_tray_look_test).
set(CROWN_SOURCES_TRAY_PURE
        src/crown/ui/tray/TrayLook.h
        src/crown/ui/tray/TrayLook.cpp
)
set(CROWN_SOURCES_TRAY
        src/crown/ui/tray/CrownTray.h
        src/crown/ui/tray/CrownTray.cpp
        src/crown/ui/tray/TaskbarTheme.h
        src/crown/ui/tray/TaskbarTheme.cpp
        ${CROWN_SOURCES_TRAY_PURE}
)

# ---- #43, #44 Subscriptions ----
set(CROWN_SOURCES_SUBSCRIPTIONS
        src/crown/subscriptions/ProviderLinks.h
        src/crown/subscriptions/ProviderLinks.cpp
        src/crown/subscriptions/SubscriptionDefaults.h
        src/crown/subscriptions/SubscriptionDefaults.cpp
        src/crown/subscriptions/SubscriptionTexts.h
        src/crown/subscriptions/SubscriptionTexts.cpp
        src/crown/ui/servers/ProviderPages.h
        src/crown/ui/servers/ProviderPages.cpp
        src/crown/ui/servers/SubscriptionDialogs.h
        src/crown/ui/servers/SubscriptionDialogs.cpp
)

# ---- #34 Auto selector: no idle restarts of an exhausted pool, no ranking by another network; what «Авто» learned (ADR 0014) ----
set(CROWN_SOURCES_AUTOSELECTOR
        src/crown/autoselector/ExhaustedPool.h
        src/crown/autoselector/ExhaustedPool.cpp
        src/crown/autoselector/Country.h
        src/crown/autoselector/Country.cpp
        src/crown/autoselector/WarmCutoff.h
        src/crown/autoselector/WarmCutoff.cpp
        src/crown/autoselector/AutoMemory.h
        src/crown/autoselector/AutoMemory.cpp
        src/crown/autoselector/MemoryFile.h
        src/crown/autoselector/MemoryFile.cpp
        # #32: the managed «Авто» get the core's tuning at each Start
        src/crown/connection/StartPrepare.h
        src/crown/connection/StartPrepare.cpp
)

# ---- #9 Updates: the check, the download with its SHA-256, the silent installer on Windows ----
set(CROWN_SOURCES_UPDATES
        src/crown/update/Updater.h
        src/crown/update/Updater.cpp
        src/crown/ui/update/UpdateUi.h
        src/crown/ui/update/UpdateUi.cpp
)
if (WIN32)
    list(APPEND CROWN_SOURCES_UPDATES src/crown/update/Installer.h src/crown/update/InstallerWindows.cpp src/crown/update/WifiWindows.cpp)
    set_property(SOURCE src/crown/update/WifiWindows.cpp PROPERTY SKIP_UNITY_BUILD_INCLUSION ON)
    target_link_libraries(Throne PRIVATE ole32 uuid iphlpapi)
elseif (APPLE)
    list(APPEND CROWN_SOURCES_UPDATES src/crown/update/WifiMac.mm)
    set_source_files_properties(src/crown/update/WifiMac.mm PROPERTIES COMPILE_OPTIONS "-fobjc-arc" SKIP_UNITY_BUILD_INCLUSION ON)
    target_link_libraries(Throne PRIVATE "-framework Network")
else ()
    list(APPEND CROWN_SOURCES_UPDATES src/crown/update/WifiLinux.cpp)
endif ()

# ---- #105 Remote changes: applying them, the notification and «Изменения администратора» ----
set(CROWN_SOURCES_REMOTE_CHANGES
        src/crown/telemetry/RemoteChanges.h
        src/crown/telemetry/RemoteChanges.cpp
        src/crown/telemetry/RemoteChangeText.h
        src/crown/telemetry/RemoteChangeText.cpp
        src/crown/ui/telemetry/RemoteHistory.h
        src/crown/ui/telemetry/RemoteHistory.cpp
)

# A test build reads releases from a local server named by CROWN_UPDATE_SOURCE (src/crown/update/Updater.cpp); release
# builds never do.
option(CROWN_UPDATE_TEST_SOURCE "Read Crown releases from CROWN_UPDATE_SOURCE, a local test server" OFF)

# ---- #89 Repair: the OS checks of the TUN service and the firewall ----
set(CROWN_SOURCES_REPAIR_OS_SERVICE
        src/crown/repair/os/OsCheck.h
        src/crown/repair/os/OsCheck.cpp
        src/crown/repair/os/OsPlatform.h
        src/crown/repair/os/OsPlatform.cpp
        src/crown/repair/os/ServiceCheck.h
        src/crown/repair/os/ServiceCheck.cpp
        src/crown/repair/os/FirewallCheck.h
        src/crown/repair/os/FirewallCheck.cpp
)

# ---- #91 «Починка»: the rollback journal on disk and the fixes of the client's settings ----
set(CROWN_SOURCES_REPAIR_JOURNAL
        src/crown/repair/ClientRepairFixes.h
        src/crown/repair/ClientRepairFixes.cpp
        src/crown/repair/RepairFix.h
        src/crown/repair/RepairJournal.h
        src/crown/repair/RepairJournal.cpp
)
# A test build applies one fix at its start from CROWN_REPAIR_DEBUG_APPLY (ClientRepairFixes::DebugApplyFromEnvironment),
# for the live check of the journal; release builds never do.
option(CROWN_REPAIR_TEST_HOOK "Apply the fix named by CROWN_REPAIR_DEBUG_APPLY at the start (test builds only)" OFF)
# ---- #102 Telemetry: the client's crash records and the core's panics ----
set(CROWN_SOURCES_TELEMETRY_CRASHES
        src/crown/telemetry/CrashFolder.h
        src/crown/telemetry/CrashFolder.cpp
        src/crown/telemetry/CrashRecord.h
        src/crown/telemetry/CrashRecord.cpp
        src/crown/telemetry/Crashes.h
        src/crown/telemetry/Crashes.cpp
)
# A test build crashes on --crown-test-crash and sends the crash files without SetDevice on --crown-test-send-crashes
# (src/crown/telemetry/Crashes.cpp); release builds never do.
option(CROWN_TELEMETRY_TEST_HOOKS "Crash on --crown-test-crash, a test build for the crash records" OFF)
# The checks of the crash files and records: `cmake --build build --target crown_crash_tests`, then run it.
option(CROWN_TESTS "Build Crown's C++ checks" OFF)

# ---- #88 Repair: the screen, the verdict and the entry points ----
set(CROWN_SOURCES_REPAIR_SCREEN
        src/crown/repair/RepairScreenModel.h
        src/crown/repair/RepairScreenModel.cpp
        src/crown/ui/repair/RepairActions.h
        src/crown/ui/repair/RepairActions.cpp
        src/crown/ui/repair/RepairDemo.h
        src/crown/ui/repair/RepairDemo.cpp
        src/crown/ui/repair/RepairEntry.h
        src/crown/ui/repair/RepairEntry.cpp
        src/crown/ui/repair/RepairPage.h
        src/crown/ui/repair/RepairPage.cpp
        src/crown/ui/repair/RepairTexts.h
        src/crown/ui/repair/RepairTexts.cpp
)

# ---- #94 «Починка»: the run — the steps of the core and the client, the fixes with their rollback, the stop ----
set(CROWN_SOURCES_REPAIR_RUN
        src/crown/repair/RepairEngine.h
        src/crown/repair/RepairEngine.cpp
        src/crown/repair/RepairThreads.h
        src/crown/repair/RepairThreads.cpp
        src/crown/repair/DesktopRepairChecks.h
        src/crown/repair/DesktopRepairChecks.cpp
        src/crown/repair/RepairRunner.h
        src/crown/repair/RepairRunner.cpp
        src/crown/repair/RepairRunRecord.h
        src/crown/repair/RepairRunRecord.cpp
)

# ---- #106 Telemetry: «Телеметрия», the log to support ----
set(CROWN_SOURCES_TELEMETRY_SUPPORT
        src/crown/telemetry/SupportLog.h
        src/crown/telemetry/SupportLog.cpp
        src/crown/ui/settings/TelemetrySettings.h
        src/crown/ui/settings/TelemetrySettings.cpp
)

# ---- #90 «Починка»: OS checks — other VPNs and clients, the system proxy and the port ----
# OsCheck and OsPlatform (shared with #89) are in the list above.
set(CROWN_SOURCES_REPAIR_OS_CONFLICT
        src/crown/repair/os/ConflictCheck.h
        src/crown/repair/os/ConflictCheck.cpp
        src/crown/repair/os/ProxyPortCheck.h
        src/crown/repair/os/ProxyPortCheck.cpp
)
if (WIN32)
    list(APPEND CROWN_SOURCES_REPAIR_OS_CONFLICT src/crown/repair/os/OsPlatform_win.cpp)
    # <windows.h> stays in its own translation unit.
    set_property(SOURCE src/crown/repair/os/OsPlatform_win.cpp PROPERTY SKIP_UNITY_BUILD_INCLUSION ON)
elseif (APPLE)
    list(APPEND CROWN_SOURCES_REPAIR_OS_CONFLICT src/crown/repair/os/OsPlatform_macos.cpp)
else ()
    list(APPEND CROWN_SOURCES_REPAIR_OS_CONFLICT src/crown/repair/os/OsPlatform_linux.cpp)
endif ()
# The VM test driver of these checks (OsProbe) is built only on request, never in a release: it follows environment
# variables, so in an elevated Crown it would act for whoever can set them.
option(CROWN_REPAIR_OS_PROBE "Build the test driver of the OS checks of «Починка» (VM tests only)" OFF)
if (CROWN_REPAIR_OS_PROBE)
    list(APPEND CROWN_SOURCES_REPAIR_OS_CONFLICT src/crown/repair/os/OsProbe.h src/crown/repair/os/OsProbe.cpp)
    target_compile_definitions(Throne PRIVATE CROWN_REPAIR_OS_PROBE)
endif ()

# ---- #104 Telemetry: the settings snapshot without secrets ----
# The pure part (labels, building, the queue's rules) also goes into crown_snapshot_test.
set(CROWN_SOURCES_SNAPSHOT_PURE
        src/crown/telemetry/SettingsSnapshot.h
        src/crown/telemetry/SettingsSnapshot.cpp
        src/crown/telemetry/SnapshotLabels.h
        src/crown/telemetry/SnapshotLabels.cpp
        src/crown/telemetry/SnapshotQueue.h
        src/crown/telemetry/SnapshotQueue.cpp
)
set(CROWN_SOURCES_SNAPSHOT
        ${CROWN_SOURCES_SNAPSHOT_PURE}
        src/crown/telemetry/TelemetrySnapshot.h
        src/crown/telemetry/TelemetrySnapshot.cpp
)

# ---- #95 «Починка»: the report saved by the client ----
set(CROWN_SOURCES_REPAIR_REPORT
        src/crown/repair/RepairReport.h
        src/crown/repair/RepairReport.cpp
        src/crown/ui/repair/RepairReportSave.h
        src/crown/ui/repair/RepairReportSave.cpp
)

# ---- #139 Telemetry: the server, the own servers, the restart and the «Авто» rebuild of each Start ----
# The own servers of a config, pure, so crown_start_servers_test builds them too. Its caller,
# connection/StartPrepare, is in the #34 section.
set(CROWN_SOURCES_START_TELEMETRY
        src/crown/telemetry/StartServers.h
        src/crown/telemetry/StartServers.cpp
)

# ---- #103 Telemetry: the device, the state on disk, the causes to send, subscription_update ----
set(CROWN_SOURCES_TELEMETRY_DEVICE
        src/crown/telemetry/SubscriptionEvent.h
        src/crown/telemetry/SubscriptionEvent.cpp
        src/crown/telemetry/SubscriptionTelemetry.h
        src/crown/telemetry/SubscriptionTelemetry.cpp
        src/crown/telemetry/TelemetryClient.h
        src/crown/telemetry/TelemetryClient.cpp
)

# ---- #44 Subscription messages: «Главная», the announcement, placeholders, the red subscription on «Серверы» ----
# The rules, pure, so crown_notices_test builds them too.
set(CROWN_SOURCES_NOTICES_PURE
        src/crown/subscriptions/AnnounceLinks.h
        src/crown/subscriptions/AnnounceLinks.cpp
        src/crown/subscriptions/SubscriptionNotices.h
        src/crown/subscriptions/SubscriptionNotices.cpp
)
set(CROWN_SOURCES_NOTICES
        ${CROWN_SOURCES_NOTICES_PURE}
        src/crown/subscriptions/NoticeBoard.h
        src/crown/subscriptions/NoticeBoard.cpp
        src/crown/subscriptions/NoticeTexts.h
        src/crown/subscriptions/NoticeTexts.cpp
        src/crown/ui/home/BannerAction.h
        src/crown/ui/home/BannerAction.cpp
        src/crown/ui/home/SubscriptionNotice.h
        src/crown/ui/home/SubscriptionNotice.cpp
)

# ---- #192 «Сервер … перестал отвечать» when «Авто» runs: its pick is checked, its exhausted pool counts ----
set(CROWN_SOURCES_SERVER_HEALTH_PURE
        src/crown/connection/ServerHealth.h
        src/crown/connection/ServerHealth.cpp
)

# ---- #241 Seasonal game, independent of the home page and telemetry ----
set(CROWN_RUNNER_MODEL
        src/crown/ui/game/Course.cpp
        src/crown/ui/game/Course.h
        src/crown/ui/game/Places.cpp
        src/crown/ui/game/Places.h
        res/crown/runner/runner.qrc
)
set(CROWN_RUNNER
        ${CROWN_RUNNER_MODEL}
        src/crown/ui/game/Audio.cpp
        src/crown/ui/game/Audio.h
        src/crown/ui/game/Game.cpp
        src/crown/ui/game/Game.h
        src/crown/ui/game/Scene.cpp
        src/crown/ui/game/Scene.h
        src/crown/ui/game/Splash.cpp
)
set_source_files_properties(src/crown/ui/game/Audio.cpp PROPERTIES SKIP_UNITY_BUILD_INCLUSION ON)
if (WIN32)
    set(CROWN_RUNNER_AUDIO winmm)
elseif (APPLE)
    set(CROWN_RUNNER_AUDIO "-framework AudioToolbox")
endif ()
target_link_libraries(Throne PRIVATE ${CROWN_RUNNER_AUDIO})

set(CROWN_SOURCES
        ${CROWN_SOURCES_SKELETON}
        ${CROWN_SOURCES_HOME}
        ${CROWN_SOURCES_IMPORT}
        ${CROWN_SOURCES_SETTINGS}
        ${CROWN_SOURCES_ADVANCED}
        ${CROWN_SOURCES_SERVERS}
        ${CROWN_SOURCES_MODES}
        ${CROWN_SOURCES_ROUTING}
        ${CROWN_SOURCES_ONBOARDING}
        ${CROWN_SOURCES_AUTO_MODE}
        ${CROWN_SOURCES_TRAY}
        ${CROWN_SOURCES_SUBSCRIPTIONS}
        ${CROWN_SOURCES_AUTOSELECTOR}
        ${CROWN_SOURCES_UPDATES}
        ${CROWN_SOURCES_REPAIR_OS_SERVICE}
        ${CROWN_SOURCES_REPAIR_JOURNAL}
        ${CROWN_SOURCES_REPAIR_SCREEN}
        ${CROWN_SOURCES_REPAIR_RUN}
        ${CROWN_SOURCES_TELEMETRY_SUPPORT}
        ${CROWN_SOURCES_REPAIR_OS_CONFLICT}
        ${CROWN_SOURCES_TELEMETRY_CRASHES}
        ${CROWN_SOURCES_SNAPSHOT}
        ${CROWN_SOURCES_REPAIR_REPORT}
        ${CROWN_SOURCES_REMOTE_CHANGES}
        ${CROWN_SOURCES_START_TELEMETRY}
        ${CROWN_SOURCES_TELEMETRY_DEVICE}
        ${CROWN_SOURCES_NOTICES}
        ${CROWN_SOURCES_SERVER_HEALTH_PURE}
        ${CROWN_RUNNER}
        src/crown/ui/game/Leaderboard.cpp
        src/crown/ui/game/Leaderboard.h
)
target_sources(Throne PRIVATE ${CROWN_SOURCES} res/crown/crown.qrc res/crown/tray/tray.qrc)

# The settings snapshot test (CROWN_TESTS, above), run by ctest: `cmake --build build --target crown_snapshot_test`,
# `ctest --test-dir build`. It builds only the pure sources it covers, without the app.
if (CROWN_TESTS)
    enable_testing()
    find_package(Qt6 REQUIRED COMPONENTS Test)
    qt_add_executable(crown_update_cache_test src/crown/update/CacheTest.cpp)
    target_include_directories(crown_update_cache_test PRIVATE ${CMAKE_CURRENT_SOURCE_DIR})
    target_link_libraries(crown_update_cache_test PRIVATE Qt6::Core Qt6::Test)
    set_target_properties(crown_update_cache_test PROPERTIES AUTOMOC ON UNITY_BUILD OFF WIN32_EXECUTABLE OFF MACOSX_BUNDLE OFF)
    add_test(NAME crown_update_cache_test COMMAND crown_update_cache_test)

    set(CROWN_SNAPSHOT_TEST_SOURCES
            src/crown/telemetry/tests/SnapshotTest.h
            src/crown/telemetry/tests/SnapshotTest.cpp
            ${CROWN_SOURCES_SNAPSHOT_PURE}
            src/database/SettingsSchema.cpp
    )
    if (WIN32)
        list(APPEND CROWN_SNAPSHOT_TEST_SOURCES src/sys/windows/WinVersion.cpp)
    endif ()
    qt_add_executable(crown_snapshot_test ${CROWN_SNAPSHOT_TEST_SOURCES})
    set_property(TARGET crown_snapshot_test PROPERTY AUTOMOC ON)
    target_include_directories(crown_snapshot_test PRIVATE ${CMAKE_CURRENT_SOURCE_DIR})
    target_link_libraries(crown_snapshot_test PRIVATE Qt6::Core Qt6::Gui Qt6::Network Qt6::Test)
    set_target_properties(crown_snapshot_test PROPERTIES UNITY_BUILD OFF WIN32_EXECUTABLE OFF MACOSX_BUNDLE OFF)
    add_test(NAME crown_snapshot_test COMMAND crown_snapshot_test)

    # The own servers CrownPrepareStart names (#139): `cmake --build build --target crown_start_servers_test`.
    qt_add_executable(crown_start_servers_test
            src/crown/telemetry/tests/StartServersTest.cpp
            ${CROWN_SOURCES_START_TELEMETRY}
    )
    target_include_directories(crown_start_servers_test PRIVATE ${CMAKE_CURRENT_SOURCE_DIR})
    target_link_libraries(crown_start_servers_test PRIVATE Qt6::Core Qt6::Test)
    set_property(TARGET crown_start_servers_test PROPERTY AUTOMOC ON)
    set_target_properties(crown_start_servers_test PROPERTIES UNITY_BUILD OFF WIN32_EXECUTABLE OFF MACOSX_BUNDLE OFF)
    add_test(NAME crown_start_servers_test COMMAND crown_start_servers_test)

    # The subscription messages (#44): `cmake --build build --target crown_notices_test`.
    qt_add_executable(crown_notices_test
            src/crown/subscriptions/tests/NoticesTest.cpp
            src/crown/subscriptions/ProviderLinks.h
            src/crown/subscriptions/ProviderLinks.cpp
            ${CROWN_SOURCES_NOTICES_PURE}
    )
    target_include_directories(crown_notices_test PRIVATE ${CMAKE_CURRENT_SOURCE_DIR})
    target_link_libraries(crown_notices_test PRIVATE Qt6::Core Qt6::Test)
    set_property(TARGET crown_notices_test PROPERTY AUTOMOC ON)
    set_target_properties(crown_notices_test PROPERTIES UNITY_BUILD OFF WIN32_EXECUTABLE OFF MACOSX_BUNDLE OFF)
    add_test(NAME crown_notices_test COMMAND crown_notices_test)

    # «Сервисы маршрутизации» and «Свои правила» in «Умный» (#163): `cmake --build build --target crown_routing_test`.
    qt_add_executable(crown_routing_test
            src/crown/routing/tests/RoutingTest.cpp
            ${CROWN_SOURCES_ROUTING_PURE}
    )
    target_include_directories(crown_routing_test PRIVATE ${CMAKE_CURRENT_SOURCE_DIR})
    target_link_libraries(crown_routing_test PRIVATE Qt6::Core Qt6::Test)
    set_property(TARGET crown_routing_test PROPERTY AUTOMOC ON)
    set_target_properties(crown_routing_test PROPERTIES UNITY_BUILD OFF WIN32_EXECUTABLE OFF MACOSX_BUNDLE OFF)
    add_test(NAME crown_routing_test COMMAND crown_routing_test)

    # The address «Адрес прокси» shows (#165): `cmake --build build --target crown_local_proxy_test`.
    qt_add_executable(crown_local_proxy_test
            src/crown/connection/tests/LocalProxyTest.cpp
            src/crown/connection/LocalProxy.h
            src/crown/connection/LocalProxy.cpp
    )
    target_include_directories(crown_local_proxy_test PRIVATE ${CMAKE_CURRENT_SOURCE_DIR})
    if (WIN32)
        target_sources(crown_local_proxy_test PRIVATE src/sys/windows/WinVersion.cpp)
    endif ()
    target_link_libraries(crown_local_proxy_test PRIVATE Qt6::Core Qt6::Gui Qt6::Network Qt6::Test)
    set_property(TARGET crown_local_proxy_test PROPERTY AUTOMOC ON)
    set_target_properties(crown_local_proxy_test PROPERTIES UNITY_BUILD OFF WIN32_EXECUTABLE OFF MACOSX_BUNDLE OFF)
    add_test(NAME crown_local_proxy_test COMMAND crown_local_proxy_test)

    # The wrapping of a narrow window (#185): `cmake --build build --target crown_wrap_lines_test`.
    qt_add_executable(crown_wrap_lines_test
            src/crown/ui/widgets/tests/WrapLinesTest.cpp
            src/crown/ui/widgets/WrapLines.h
            src/crown/ui/widgets/WrapLines.cpp
    )
    target_include_directories(crown_wrap_lines_test PRIVATE ${CMAKE_CURRENT_SOURCE_DIR})
    target_link_libraries(crown_wrap_lines_test PRIVATE Qt6::Core Qt6::Test)
    set_property(TARGET crown_wrap_lines_test PROPERTY AUTOMOC ON)
    set_target_properties(crown_wrap_lines_test PROPERTIES UNITY_BUILD OFF WIN32_EXECUTABLE OFF MACOSX_BUNDLE OFF)
    add_test(NAME crown_wrap_lines_test COMMAND crown_wrap_lines_test)

    qt_add_executable(crown_popup_position_test
            src/crown/ui/widgets/tests/PopupPositionTest.cpp
            src/crown/ui/widgets/PopupPosition.cpp
    )
    target_include_directories(crown_popup_position_test PRIVATE ${CMAKE_CURRENT_SOURCE_DIR})
    target_link_libraries(crown_popup_position_test PRIVATE Qt6::Core Qt6::Test)
    set_target_properties(crown_popup_position_test PROPERTIES AUTOMOC ON UNITY_BUILD OFF WIN32_EXECUTABLE OFF MACOSX_BUNDLE OFF)
    add_test(NAME crown_popup_position_test COMMAND crown_popup_position_test)

    # The tray icon's look by state, method and taskbar, and its pictures (#169): `cmake --build build --target crown_tray_look_test`.
    qt_add_executable(crown_tray_look_test
            src/crown/ui/tray/tests/TrayLookTest.cpp
            ${CROWN_SOURCES_TRAY_PURE}
            res/crown/tray/tray.qrc
    )
    target_include_directories(crown_tray_look_test PRIVATE ${CMAKE_CURRENT_SOURCE_DIR})
    target_link_libraries(crown_tray_look_test PRIVATE Qt6::Core Qt6::Gui Qt6::Test)
    set_property(TARGET crown_tray_look_test PROPERTY AUTOMOC ON)
    set_property(TARGET crown_tray_look_test PROPERTY AUTORCC ON)
    set_target_properties(crown_tray_look_test PROPERTIES UNITY_BUILD OFF WIN32_EXECUTABLE OFF MACOSX_BUNDLE OFF)
    add_test(NAME crown_tray_look_test COMMAND crown_tray_look_test)

    # The onboarding at start (#166): `cmake --build build --target crown_onboarding_test`.
    qt_add_executable(crown_onboarding_test
            src/crown/onboarding/tests/OnboardingTest.cpp
            ${CROWN_SOURCES_ONBOARDING_PURE}
    )
    target_include_directories(crown_onboarding_test PRIVATE ${CMAKE_CURRENT_SOURCE_DIR})
    target_link_libraries(crown_onboarding_test PRIVATE Qt6::Core Qt6::Test)
    set_property(TARGET crown_onboarding_test PROPERTY AUTOMOC ON)
    set_target_properties(crown_onboarding_test PROPERTIES UNITY_BUILD OFF WIN32_EXECUTABLE OFF MACOSX_BUNDLE OFF)
    add_test(NAME crown_onboarding_test COMMAND crown_onboarding_test)

    # What «Сервер … перестал отвечать» rests on when «Авто» runs (#192): `cmake --build build --target crown_server_health_test`.
    qt_add_executable(crown_server_health_test
            src/crown/connection/tests/ServerHealthTest.cpp
            ${CROWN_SOURCES_SERVER_HEALTH_PURE}
    )
    target_include_directories(crown_server_health_test PRIVATE ${CMAKE_CURRENT_SOURCE_DIR})
    target_link_libraries(crown_server_health_test PRIVATE Qt6::Core Qt6::Test)
    set_property(TARGET crown_server_health_test PROPERTY AUTOMOC ON)
    set_target_properties(crown_server_health_test PROPERTIES UNITY_BUILD OFF WIN32_EXECUTABLE OFF MACOSX_BUNDLE OFF)
    add_test(NAME crown_server_health_test COMMAND crown_server_health_test)

    # The file with what «Авто» learned (ADR 0014): `cmake --build build --target crown_auto_memory_test`.
    qt_add_executable(crown_auto_memory_test
            src/crown/autoselector/tests/MemoryFileTest.cpp
            src/crown/autoselector/MemoryFile.h
            src/crown/autoselector/MemoryFile.cpp
    )
    target_include_directories(crown_auto_memory_test PRIVATE ${CMAKE_CURRENT_SOURCE_DIR})
    target_link_libraries(crown_auto_memory_test PRIVATE Qt6::Core Qt6::Test)
    set_property(TARGET crown_auto_memory_test PROPERTY AUTOMOC ON)
    set_target_properties(crown_auto_memory_test PROPERTIES UNITY_BUILD OFF WIN32_EXECUTABLE OFF MACOSX_BUNDLE OFF)
    add_test(NAME crown_auto_memory_test COMMAND crown_auto_memory_test)

    qt_add_executable(crown_runner_test src/crown/ui/game/tests/CourseTest.cpp ${CROWN_RUNNER_MODEL})
    target_link_libraries(crown_runner_test PRIVATE Qt6::Core Qt6::Test)
    set_target_properties(crown_runner_test PROPERTIES AUTOMOC ON AUTORCC ON UNITY_BUILD OFF WIN32_EXECUTABLE OFF MACOSX_BUNDLE OFF)
    add_test(NAME crown_runner_test COMMAND crown_runner_test)

    # Plays at 1 % volume and needs a sound device: without one (CI, the VMs) it is skipped.
    qt_add_executable(crown_runner_audio_test src/crown/ui/game/tests/AudioTest.cpp src/crown/ui/game/Audio.cpp
            res/crown/runner/runner.qrc)
    target_link_libraries(crown_runner_audio_test PRIVATE Qt6::Core ${CROWN_RUNNER_AUDIO})
    set_target_properties(crown_runner_audio_test PROPERTIES AUTORCC ON UNITY_BUILD OFF WIN32_EXECUTABLE OFF MACOSX_BUNDLE OFF)
    add_test(NAME crown_runner_audio_test COMMAND crown_runner_audio_test)
    set_tests_properties(crown_runner_audio_test PROPERTIES SKIP_RETURN_CODE 77 TIMEOUT 30)

    # Interactive fixture for the VM, intentionally excluded from ctest.
    qt_add_executable(crown_runner_demo EXCLUDE_FROM_ALL
            src/crown/ui/game/tests/Demo.cpp ${CROWN_RUNNER}
            src/crown/CrownSettings.cpp src/crown/ui/theme/SimpleTheme.cpp
            src/crown/servers/Countries.cpp src/global/CountryHelper.cpp
            src/crown/ui/widgets/Pressable.cpp src/crown/ui/widgets/Buttons.cpp
            src/crown/ui/widgets/Icons.cpp src/crown/ui/widgets/Overlays.cpp)
    target_include_directories(crown_runner_demo PRIVATE ${CMAKE_CURRENT_SOURCE_DIR})
    target_link_libraries(crown_runner_demo PRIVATE Qt6::Widgets ${CROWN_RUNNER_AUDIO})
    set_target_properties(crown_runner_demo PROPERTIES AUTOMOC ON AUTORCC ON UNITY_BUILD OFF)
endif ()

# <windows.h> stays in its own translation unit.
set_property(SOURCE src/crown/ui/NativeTitleBar.cpp src/crown/update/InstallerWindows.cpp src/crown/telemetry/CrashRecord.cpp
        src/crown/ui/tray/TaskbarTheme.cpp
        PROPERTY SKIP_UNITY_BUILD_INCLUSION ON)
if (CROWN_UPDATE_TEST_SOURCE)
    target_compile_definitions(Throne PRIVATE CROWN_UPDATE_TEST_SOURCE)
endif ()
# OsPlatform.cpp includes <windows.h> and TaskSchedulerCom.h, whose anonymous helpers AutoRun.cpp and CoreElevation.cpp also define.
set_property(SOURCE src/crown/repair/os/OsPlatform.cpp PROPERTY SKIP_UNITY_BUILD_INCLUSION ON)
if (CROWN_REPAIR_TEST_HOOK)
    target_compile_definitions(Throne PRIVATE CROWN_REPAIR_TEST_HOOK)
endif ()
if (CROWN_TELEMETRY_TEST_HOOKS)
    target_compile_definitions(Throne PRIVATE CROWN_TELEMETRY_TEST_HOOKS)
endif ()
if (UNIX)
    # dladdr of the crash record handler (src/crown/telemetry/CrashRecord.cpp): in libdl before glibc 2.34.
    target_link_libraries(Throne PRIVATE ${CMAKE_DL_LIBS})
endif ()
if (CROWN_TESTS)
    qt_add_executable(crown_crash_tests
            src/crown/telemetry/tests/CrashFilesTest.cpp
            src/crown/telemetry/CrashFolder.cpp
            src/crown/telemetry/CrashRecord.cpp)
    target_include_directories(crown_crash_tests PRIVATE ${CMAKE_CURRENT_SOURCE_DIR})
    target_link_libraries(crown_crash_tests PRIVATE Qt6::Core)
    set_target_properties(crown_crash_tests PROPERTIES UNITY_BUILD OFF WIN32_EXECUTABLE OFF MACOSX_BUNDLE OFF)
    # #144: Throne's own kill of the core is no crash (Configs_sys::IsOwnKill), checked on real child processes.
    qt_add_executable(crown_core_exit_test src/crown/telemetry/tests/CoreExitTest.cpp)
    target_include_directories(crown_core_exit_test PRIVATE ${CMAKE_CURRENT_SOURCE_DIR})
    target_link_libraries(crown_core_exit_test PRIVATE Qt6::Core)
    set_target_properties(crown_core_exit_test PROPERTIES UNITY_BUILD OFF WIN32_EXECUTABLE OFF MACOSX_BUNDLE OFF)
    add_test(NAME crown_core_exit_test COMMAND crown_core_exit_test)
    if (NOT WIN32)
        add_executable(crown_crash_record_posix_test
                src/crown/telemetry/tests/CrashRecordPosixTest.cpp
                src/crown/telemetry/CrashRecord.cpp)
        target_include_directories(crown_crash_record_posix_test PRIVATE ${CMAKE_CURRENT_SOURCE_DIR})
        target_link_libraries(crown_crash_record_posix_test PRIVATE ${CMAKE_DL_LIBS})
    endif ()
endif ()
if (WIN32)
    target_link_libraries(Throne PRIVATE dwmapi)
endif ()

# Crown's own translation, apart from Throne's, so neither lupdate rewrites the other's files. Throne's lupdate skips
# src/crown; `cmake --build build --target crown_lupdate` refreshes res/translations/crown_ru_RU.ts (Qt 6.7+).
set(CROWN_TS_FILES res/translations/crown_ru_RU.ts)
set_property(TARGET Throne APPEND PROPERTY QT_EXCLUDE_SOURCES_FROM_TRANSLATION "${CMAKE_CURRENT_SOURCE_DIR}/src/crown/*")
if (Qt6_VERSION VERSION_GREATER_EQUAL 6.7.0)
    qt_add_lupdate(TS_FILES ${CROWN_TS_FILES}
            SOURCES ${CROWN_SOURCES}
            INCLUDE_DIRECTORIES ${CMAKE_CURRENT_SOURCE_DIR}
            LUPDATE_TARGET crown_lupdate
            OPTIONS -locations none -no-obsolete)
endif ()
# lrelease by hand: before Qt 6.7 a second qt_add_lrelease(Throne ...) clashes on the Throne_lrelease target.
set(CROWN_QM_DIR ${CMAKE_CURRENT_BINARY_DIR}/crown_i18n)
file(MAKE_DIRECTORY ${CROWN_QM_DIR})
set(CROWN_QM_FILES)
foreach (crown_ts ${CROWN_TS_FILES})
    get_filename_component(crown_qm_name ${crown_ts} NAME_WE)
    set(crown_qm ${CROWN_QM_DIR}/${crown_qm_name}.qm)
    add_custom_command(OUTPUT ${crown_qm}
            COMMAND Qt6::lrelease -silent ${CMAKE_CURRENT_SOURCE_DIR}/${crown_ts} -qm ${crown_qm}
            DEPENDS ${CMAKE_CURRENT_SOURCE_DIR}/${crown_ts}
            VERBATIM)
    list(APPEND CROWN_QM_FILES ${crown_qm})
endforeach ()
qt_add_resources(Throne crown_translations
        PREFIX /crown/i18n
        BASE ${CROWN_QM_DIR}
        FILES ${CROWN_QM_FILES})

# #91: the self-test of the rollback journal of «Починка» (the scenarios of RepairRollbackTest.kt), Qt Core only and
# built on demand: `cmake --build build --target crown_repair_journal_selftest`, then run it; exit code 0 = all pass.
add_executable(crown_repair_journal_selftest EXCLUDE_FROM_ALL
        src/crown/repair/RepairJournal.cpp
        src/crown/repair/RepairJournalSelftest.cpp)
target_include_directories(crown_repair_journal_selftest PRIVATE ${CMAKE_CURRENT_SOURCE_DIR})
target_link_libraries(crown_repair_journal_selftest PRIVATE Qt6::Core)

# #94: the self-test of the run of «Починка» (the engine scenarios of RepairEngineTest.kt and RepairRollbackTest.kt), Qt
# Core only and built on demand: `cmake --build build --target crown_repair_engine_selftest`, then run it; exit code 0 =
# all pass.
add_executable(crown_repair_engine_selftest EXCLUDE_FROM_ALL
        src/crown/repair/RepairEngine.cpp
        src/crown/repair/RepairJournal.cpp
        src/crown/repair/RepairEngineSelftest.cpp)
target_include_directories(crown_repair_engine_selftest PRIVATE ${CMAKE_CURRENT_SOURCE_DIR})
target_link_libraries(crown_repair_engine_selftest PRIVATE Qt6::Core)

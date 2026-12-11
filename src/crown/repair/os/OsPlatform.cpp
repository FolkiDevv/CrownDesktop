#include "src/crown/repair/os/OsPlatform.h"

#include <QDir>
#include <QProcess>
#include <QSet>

#include <algorithm>
#include <iterator>

#ifdef Q_OS_WIN
#include <windows.h>
#include <netfw.h>
#include "include/sys/windows/TaskSchedulerCom.h"
#endif

namespace Crown::Repair::Os::Platform {

#ifdef Q_OS_WIN
    namespace {
        QString repairOsHresult(HRESULT hr) {
            if (hr == E_ACCESSDENIED || hr == HRESULT_FROM_WIN32(ERROR_ACCESS_DENIED)) return QStringLiteral("access_denied");
            return QStringLiteral("hresult 0x%1").arg(quint32(hr), 8, 16, QLatin1Char('0'));
        }

        bool repairOsTaskMissing(HRESULT hr) {
            return hr == HRESULT_FROM_WIN32(ERROR_FILE_NOT_FOUND) || hr == HRESULT_FROM_WIN32(ERROR_PATH_NOT_FOUND);
        }

        // The root folder of the Task Scheduler; *hr says why when it is null. Needs a COM apartment on this thread.
        TaskPtr<ITaskFolder> repairOsTaskRoot(HRESULT *hr) {
            TaskPtr<ITaskService> service;
            TaskPtr<ITaskFolder> folder;
            *hr = CoCreateInstance(__uuidof(TaskScheduler), nullptr, CLSCTX_INPROC_SERVER, IID_PPV_ARGS(service.put()));
            if (SUCCEEDED(*hr)) *hr = service->Connect(VARIANT{}, VARIANT{}, VARIANT{}, VARIANT{});
            if (SUCCEEDED(*hr)) *hr = service->GetFolder(TaskBstr(QStringLiteral("\\")), folder.put());
            return folder;
        }

        QString repairOsTakeBstr(BSTR value) {
            QString text = value == nullptr ? QString() : QString::fromWCharArray(value, int(SysStringLen(value)));
            SysFreeString(value);
            return text;
        }

        // A comparable form of a program path: environment variables expanded, one separator, no dot segments, lower case.
        QString repairOsProgramKey(const QString &path) {
            QString expanded = path.trimmed();
            if (expanded.contains(QLatin1Char('%'))) {
                wchar_t buffer[MAX_PATH * 2];
                const DWORD size = ExpandEnvironmentStringsW(qUtf16Printable(expanded), buffer, DWORD(std::size(buffer)));
                if (size > 0 && size <= std::size(buffer)) expanded = QString::fromWCharArray(buffer, int(size) - 1);
            }
            if (expanded.size() >= 2 && expanded.startsWith(QLatin1Char('"')) && expanded.endsWith(QLatin1Char('"'))) {
                expanded = expanded.mid(1, expanded.size() - 2);
            }
            if (expanded.isEmpty()) return {};
            return QDir::cleanPath(QDir::fromNativeSeparators(expanded)).toLower();
        }
    } // namespace

    ServiceProbe ScheduledTask(const QString &name) {
        if (name.isEmpty()) return {ServiceState::Missing, QStringLiteral("task_unnamed")};
        ComApartment apartment;
        HRESULT hr = S_OK;
        const TaskPtr<ITaskFolder> root = repairOsTaskRoot(&hr);
        if (!root) return {ServiceState::Unknown, QStringLiteral("task_scheduler ") + repairOsHresult(hr)};
        TaskPtr<IRegisteredTask> task;
        hr = root->GetTask(TaskBstr(name), task.put());
        if (repairOsTaskMissing(hr)) return {ServiceState::Missing, QStringLiteral("task_missing")};
        if (FAILED(hr) || !task) return {ServiceState::Unknown, QStringLiteral("task ") + repairOsHresult(hr)};
        VARIANT_BOOL enabled = VARIANT_FALSE;
        hr = task->get_Enabled(&enabled);
        if (FAILED(hr)) return {ServiceState::Unknown, QStringLiteral("task_enabled ") + repairOsHresult(hr)};
        if (enabled == VARIANT_FALSE) return {ServiceState::Stopped, QStringLiteral("task_disabled")};
        TASK_STATE state = TASK_STATE_UNKNOWN;
        task->get_State(&state);
        return {ServiceState::Running, state == TASK_STATE_RUNNING ? QStringLiteral("task_running") : QStringLiteral("task_ready")};
    }

    QString SetScheduledTaskEnabled(const QString &name, bool enabled) {
        if (name.isEmpty()) return QStringLiteral("task_missing");
        ComApartment apartment;
        HRESULT hr = S_OK;
        const TaskPtr<ITaskFolder> root = repairOsTaskRoot(&hr);
        if (!root) return repairOsHresult(hr);
        TaskPtr<IRegisteredTask> task;
        hr = root->GetTask(TaskBstr(name), task.put());
        if (repairOsTaskMissing(hr)) return QStringLiteral("task_missing");
        if (FAILED(hr) || !task) return repairOsHresult(hr);
        hr = task->put_Enabled(enabled ? VARIANT_TRUE : VARIANT_FALSE);
        if (FAILED(hr)) return repairOsHresult(hr);
        // Read the stored task back: the change must have reached the Task Scheduler, not just this object.
        TaskPtr<IRegisteredTask> stored;
        VARIANT_BOOL now = VARIANT_FALSE;
        if (SUCCEEDED(root->GetTask(TaskBstr(name), stored.put())) && stored && SUCCEEDED(stored->get_Enabled(&now))
            && (now != VARIANT_FALSE) != enabled) {
            return QStringLiteral("not_saved");
        }
        return {};
    }

    QStringList FirewallOutboundBlocks(const QStringList &programs, QString *error) {
        QStringList names;
        QSet<QString> wanted;
        for (const QString &program : programs) {
            if (const QString key = repairOsProgramKey(program); !key.isEmpty()) wanted.insert(key);
        }
        if (wanted.isEmpty()) return names;

        ComApartment apartment;
        TaskPtr<INetFwPolicy2> policy;
        HRESULT hr = CoCreateInstance(__uuidof(NetFwPolicy2), nullptr, CLSCTX_INPROC_SERVER, IID_PPV_ARGS(policy.put()));
        if (FAILED(hr) || !policy) {
            if (error) *error = QStringLiteral("firewall_policy ") + repairOsHresult(hr);
            return names;
        }
        long current = 0;
        hr = policy->get_CurrentProfileTypes(&current);
        if (FAILED(hr)) {
            if (error) *error = QStringLiteral("firewall_profiles ") + repairOsHresult(hr);
            return names;
        }
        // The current profiles whose firewall is on: a rule of a profile that is off or not current blocks nothing now.
        long active = 0;
        for (const long profile : {long(NET_FW_PROFILE2_DOMAIN), long(NET_FW_PROFILE2_PRIVATE), long(NET_FW_PROFILE2_PUBLIC)}) {
            VARIANT_BOOL on = VARIANT_FALSE;
            if ((current & profile) && SUCCEEDED(policy->get_FirewallEnabled(NET_FW_PROFILE_TYPE2(profile), &on)) && on != VARIANT_FALSE) {
                active |= profile;
            }
        }
        if (active == 0) return names;

        TaskPtr<INetFwRules> rules;
        TaskPtr<IUnknown> enumUnknown;
        TaskPtr<IEnumVARIANT> rulesEnum;
        hr = policy->get_Rules(rules.put());
        if (SUCCEEDED(hr)) hr = rules->get__NewEnum(enumUnknown.put());
        if (SUCCEEDED(hr)) hr = enumUnknown->QueryInterface(IID_PPV_ARGS(rulesEnum.put()));
        if (FAILED(hr) || !rulesEnum) {
            if (error) *error = QStringLiteral("firewall_rules ") + repairOsHresult(hr);
            return names;
        }
        VARIANT item;
        VariantInit(&item);
        ULONG fetched = 0;
        while (rulesEnum->Next(1, &item, &fetched) == S_OK && fetched == 1) {
            TaskPtr<INetFwRule> rule;
            if (item.vt == VT_DISPATCH && item.pdispVal != nullptr) item.pdispVal->QueryInterface(IID_PPV_ARGS(rule.put()));
            VariantClear(&item);
            if (!rule) continue;
            VARIANT_BOOL enabled = VARIANT_FALSE;
            NET_FW_RULE_DIRECTION direction = NET_FW_RULE_DIR_IN;
            NET_FW_ACTION action = NET_FW_ACTION_ALLOW;
            long profiles = 0;
            if (FAILED(rule->get_Enabled(&enabled)) || enabled == VARIANT_FALSE) continue;
            if (FAILED(rule->get_Direction(&direction)) || direction != NET_FW_RULE_DIR_OUT) continue;
            if (FAILED(rule->get_Action(&action)) || action != NET_FW_ACTION_BLOCK) continue;
            if (FAILED(rule->get_Profiles(&profiles)) || (profiles & active) == 0) continue;
            BSTR application = nullptr;
            if (FAILED(rule->get_ApplicationName(&application))) continue;
            if (!wanted.contains(repairOsProgramKey(repairOsTakeBstr(application)))) continue;
            BSTR name = nullptr;
            QString ruleName = SUCCEEDED(rule->get_Name(&name)) ? repairOsTakeBstr(name) : QString();
            if (ruleName.isEmpty()) ruleName = QStringLiteral("(unnamed)");
            if (!names.contains(ruleName)) names << ruleName;
        }
        return names;
    }
#endif

} // namespace Crown::Repair::Os::Platform

namespace Crown::Repair::Os::Platform {
    QString RunTool(const QString &program, const QStringList &args, const QDeadlineTimer &deadline, bool *ok, QString *error) {
        *ok = false;
        const qint64 waitMs = std::clamp<qint64>(deadline.remainingTime(), 0, 4000);
        if (waitMs <= 0) {
            if (error != nullptr) *error = program + ": out of time";
            return {};
        }
        QProcess process;
        process.start(program, args);
        if (!process.waitForFinished(static_cast<int>(waitMs))) {
            if (error != nullptr) *error = program + ": " + process.errorString();
            process.kill();
            process.waitForFinished(500);
            return {};
        }
        if (process.exitStatus() != QProcess::NormalExit || process.exitCode() != 0) {
            if (error != nullptr) {
                const auto err = QString::fromLocal8Bit(process.readAllStandardError()).trimmed();
                *error = program + " " + args.join(' ') + ": " + (err.isEmpty() ? QString("exit code %1").arg(process.exitCode()) : err);
            }
            return {};
        }
        *ok = true;
        return QString::fromUtf8(process.readAllStandardOutput());
    }

    ProxyEndpoint ParseEndpoint(QString text, const QString &scheme) {
        ProxyEndpoint endpoint;
        endpoint.scheme = scheme;
        text = text.trimmed();
        if (const auto sep = text.indexOf(QLatin1String("://")); sep >= 0) {
            if (endpoint.scheme.isEmpty()) endpoint.scheme = text.left(sep).toLower();
            text = text.mid(sep + 3);
        }
        if (const auto slash = text.indexOf('/'); slash >= 0) text.truncate(slash);
        // KDE writes "http://host port".
        if (const auto space = text.lastIndexOf(' '); space > 0) {
            endpoint.host = text.left(space).trimmed();
            endpoint.port = text.mid(space + 1).trimmed().toInt();
        } else if (text.startsWith('[')) {
            const auto close = text.indexOf(']');
            endpoint.host = text.mid(1, close - 1);
            if (close >= 0 && text.mid(close + 1).startsWith(':')) endpoint.port = text.mid(close + 2).toInt();
        } else if (const auto colon = text.lastIndexOf(':'); colon > 0 && text.count(':') == 1) {
            endpoint.host = text.left(colon);
            endpoint.port = text.mid(colon + 1).toInt();
        } else {
            endpoint.host = text;
        }
        if (endpoint.host.startsWith('[') && endpoint.host.endsWith(']')) endpoint.host = endpoint.host.mid(1, endpoint.host.size() - 2);
        if (endpoint.port == 0) {
            // A proxy without a port: WinINet takes 80 for an HTTP proxy (also the one for https traffic), 1080 for SOCKS.
            endpoint.port = endpoint.scheme.startsWith(QLatin1String("socks")) ? 1080 : 80;
        }
        return endpoint;
    }
} // namespace Crown::Repair::Os::Platform

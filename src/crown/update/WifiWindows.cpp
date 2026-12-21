#include <winsock2.h>
#include <windows.h>
#include <ws2tcpip.h>
#include <netioapi.h>
#include <iphlpapi.h>
#include <netlistmgr.h>
#include <wrl/client.h>

#include "src/crown/update/Wifi.h"

namespace Crown::Update {
    bool UnmeteredWifi(unsigned index, const QString &) {
        MIB_IF_ROW2 adapter{};
        adapter.InterfaceIndex = index;
        if (GetIfEntry2(&adapter) != NO_ERROR || adapter.Type != IF_TYPE_IEEE80211 || adapter.OperStatus != IfOperStatusUp) return false;

        using Microsoft::WRL::ComPtr;
        const auto result = CoInitializeEx(nullptr, COINIT_MULTITHREADED);
        // Qt may already have initialized this worker as an STA. Use its
        // apartment in that case, without balancing someone else's call.
        if (FAILED(result) && result != RPC_E_CHANGED_MODE) return false;
        struct Apartment {
            bool owned;
            ~Apartment() { if (owned) CoUninitialize(); }
        } apartment{SUCCEEDED(result)};
        ComPtr<INetworkListManager> manager;
        if (FAILED(CoCreateInstance(CLSID_NetworkListManager, nullptr, CLSCTX_ALL, IID_PPV_ARGS(&manager)))) return false;
        ComPtr<IEnumNetworkConnections> connections;
        if (FAILED(manager->GetNetworkConnections(&connections)) || !connections) return false;

        // A system-wide cost can belong to a VPN. Match the physical adapter.
        ComPtr<INetworkConnection> connection;
        ULONG count = 0;
        while (connections->Next(1, connection.ReleaseAndGetAddressOf(), &count) == S_OK && connection) {
            GUID id{};
            if (FAILED(connection->GetAdapterId(&id)) || id != adapter.InterfaceGuid) continue;
            ComPtr<INetworkConnectionCost> cost;
            DWORD flags = NLM_CONNECTION_COST_UNKNOWN;
            return SUCCEEDED(connection.As(&cost)) && SUCCEEDED(cost->GetCost(&flags))
                && flags == NLM_CONNECTION_COST_UNRESTRICTED;
        }
        return false;
    }
}

#include "src/crown/update/Wifi.h"

#import <Network/Network.h>

namespace Crown::Update {
    bool UnmeteredWifi(unsigned index, const QString &) {
        if (@available(macOS 10.15, *)) {
            auto monitor = nw_path_monitor_create_with_type(nw_interface_type_wifi);
            auto done = dispatch_semaphore_create(0);
            __block bool eligible = false;
            __block bool answered = false;
            nw_path_monitor_set_queue(monitor, dispatch_queue_create("dev.folki.crown.update", DISPATCH_QUEUE_SERIAL));
            nw_path_monitor_set_update_handler(monitor, ^(nw_path_t path) {
                if (answered) return;
                answered = true;
                if (nw_path_get_status(path) == nw_path_status_satisfied && !nw_path_is_expensive(path) && !nw_path_is_constrained(path)) {
                    nw_path_enumerate_interfaces(path, ^bool(nw_interface_t interface) {
                        eligible = nw_interface_get_index(interface) == index && nw_interface_get_type(interface) == nw_interface_type_wifi;
                        return !eligible;
                    });
                }
                dispatch_semaphore_signal(done);
            });
            nw_path_monitor_start(monitor);
            const auto received = dispatch_semaphore_wait(done, dispatch_time(DISPATCH_TIME_NOW, NSEC_PER_SEC)) == 0;
            nw_path_monitor_cancel(monitor);
            return received && eligible;
        }
        return false;
    }
}

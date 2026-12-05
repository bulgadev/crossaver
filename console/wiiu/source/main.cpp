// transaver for the Wii U, as an Aroma plugin.
//
// Every time the Wii U Menu starts (at boot, and each time a game is
// closed) a background thread syncs every bound account's saves. When a
// game is launched, the thread stops between saves and is waited for, so a
// game never starts while one of its saves is being written. See
// docs/wiiu-plugin.md.
#include <coreinit/title.h>
#include <notifications/notifications.h>
#include <wups.h>

#include "sync.hpp"

WUPS_PLUGIN_NAME("transaver");
WUPS_PLUGIN_DESCRIPTION("Syncs game saves with a transaver server");
WUPS_PLUGIN_VERSION("v0.1.0");
WUPS_PLUGIN_AUTHOR("transaver contributors");
WUPS_PLUGIN_LICENSE("see the transaver repository");

// WUPS_PLUGIN_NAME already sets up sockets, newlib and threads; the SD
// card ("fs:/vol/external01") needs the devoptab.
WUPS_USE_WUT_DEVOPTAB();

namespace {

wiiu::Worker worker;

// The Wii U Menu's title id differs by region only in the third byte from
// the right: 0005001010040000 (JPN), ...40100 (USA), ...40200 (EUR).
bool is_wii_u_menu(uint64_t title) { return (title & ~uint64_t(0xF00)) == 0x0005001010040000ULL; }

}  // namespace

INITIALIZE_PLUGIN() { NotificationModule_InitLibrary(); }

DEINITIALIZE_PLUGIN() {
    worker.stop();
    NotificationModule_DeInitLibrary();
}

ON_APPLICATION_START() {
    if (is_wii_u_menu(OSGetTitleID())) worker.start();
}

ON_APPLICATION_REQUESTS_EXIT() { worker.stop(); }

ON_APPLICATION_ENDS() { worker.stop(); }

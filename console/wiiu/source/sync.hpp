// The plugin's background work: pairing, then syncing every save of every
// bound account. It runs on its own thread while the Wii U Menu is open.
#pragma once

#include <coreinit/thread.h>

#include <atomic>
#include <cstdint>

namespace wiiu {

inline constexpr char kDataDir[] = "fs:/vol/external01/wiiu/crossaver";

class Worker {
public:
    // Starts a sync pass unless one is running.
    void start();
    // Asks the pass to stop at the next save boundary and waits for it.
    // A save that is being written is always finished first.
    void stop();

    bool cancelled() const { return cancel_.load(); }

private:
    static int entry(int argc, const char** argv);
    void run();

    alignas(16) OSThread thread_{};
    void* stack_ = nullptr;
    bool joinable_ = false;
    std::atomic<bool> cancel_{false};
};

}  // namespace wiiu

// One sync of one save: plan with the server, then push, pull or nothing.
// The steps and their order match internal/syncer in Go; docs/sync-rule.md
// explains why each is there.
#pragma once

#include <string>

#include "crossaver/client.hpp"
#include "crossaver/platform.hpp"

namespace crossaver {

struct Target {
    std::string game;     // "switch:0100F2C0115B6000"
    std::string title;    // optional, shown in the panel
    std::string profile;  // "switch:<user id>"
    std::string game_version;
    SaveStore* save = nullptr;
};

struct Outcome {
    std::string action;  // one of action::k*
    int64_t snapshot = 0;
    int uploaded = 0;
};

class Engine {
public:
    Engine(Client& client, Log& log) : client_(client), log_(log) {}

    // Retries a few times when the line moves under us mid-sync.
    Result<Outcome> sync(const Target& t);

private:
    Result<Outcome> once(const Target& t);
    Result<int> upload(SaveStore& save, const Manifest& m, const std::vector<std::string>& hashes);
    Status restore(SaveStore& save, const Manifest& m);

    Client& client_;
    Log& log_;
};

}  // namespace crossaver

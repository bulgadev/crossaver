// Native Switch saves: users, the games that have saves, and a SaveStore
// over one game's save filesystem.
#pragma once

#include <switch.h>

#include <string>
#include <vector>

#include "crossaver/platform.hpp"

namespace nx {

struct User {
    AccountUid uid;
    std::string id;  // "switch:<uid>", the spelling yuzu-family emulators use
    std::string nickname;
};

struct Game {
    u64 app_id = 0;
    std::string id;  // "switch:0100F2C0115B6000"
    std::string title;
    std::string version;
    bool has_device_save = false;
    std::vector<AccountUid> users;  // users with an account save
};

crossaver::Result<std::vector<User>> list_users();
// Every game with a save in the user save space, with its name and version
// from the installed game's control data.
crossaver::Result<std::vector<Game>> list_games();
// Name and version of an installed game; false if it isn't installed.
bool game_info(u64 app_id, std::string* title, std::string* version);

std::string game_id(u64 app_id);
std::string user_id(AccountUid uid);

// One game's save for one user, mounted as "cxsa:/" (account) and "cxsd:/"
// (device), each when the game has one. A game with only a device save is
// synced under every bound user, as every user on the console sees it.
//
// Replacing works inside the save's journal: begin_replace deletes the
// current files, create writes new ones, and nothing is visible to the game
// until commit_replace calls fsdevCommitDevice. abort_replace unmounts
// without committing, which drops every change.
class SaveStore : public crossaver::SaveStore {
public:
    SaveStore(u64 app_id, AccountUid uid, bool account, bool device)
        : app_id_(app_id), uid_(uid), account_(account), device_(device) {}
    ~SaveStore() override { unmount(); }
    SaveStore(const SaveStore&) = delete;
    SaveStore& operator=(const SaveStore&) = delete;

    crossaver::Result<std::vector<crossaver::Entry>> scan() override;
    crossaver::Result<std::unique_ptr<crossaver::Reader>> open(const std::string& path) override;
    crossaver::Status begin_replace() override;
    crossaver::Result<std::unique_ptr<crossaver::Writer>> create(const std::string& path, uint64_t size) override;
    crossaver::Status commit_replace() override;
    void abort_replace() override;

private:
    crossaver::Status mount();
    void unmount();
    crossaver::Result<std::string> resolve(const std::string& path) const;

    u64 app_id_;
    AccountUid uid_;
    bool account_;
    bool device_;
    bool mounted_account_ = false;
    bool mounted_device_ = false;
    bool replacing_ = false;
};

}  // namespace nx

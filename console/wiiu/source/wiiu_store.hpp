// A save folder on the Wii U's storage, written the way the system expects.
#pragma once

#include <coreinit/filesystem_fsa.h>

#include <map>
#include <string>

#include "transaver/folder_store.hpp"

namespace wiiu {

// Turns a devoptab path ("storage_mlc01:/usr/save/...") into the path the
// FSA calls take ("/vol/storage_mlc01/usr/save/...").
std::string fsa_path(const std::string& path);

// FolderStore plus two steps games need. Every staged file and folder gets
// mode 0x666 before the swap, and the volume is flushed after it. That's
// what SaveMii does after a restore (src/savemng.cpp at 96cbdce).
class Store : public transaver::FolderStore {
public:
    // volume: the devoptab name the save lives on, e.g. "storage_mlc01".
    Store(std::map<std::string, std::string> areas, std::string volume, FSAClientHandle fsa)
        : FolderStore(std::move(areas)), volume_(std::move(volume)), fsa_(fsa) {}

protected:
    transaver::Status prepare_staged(const std::string& dir) override;
    transaver::Status after_commit() override;

private:
    transaver::Status set_mode(const std::string& path);

    std::string volume_;
    FSAClientHandle fsa_;
};

}  // namespace wiiu

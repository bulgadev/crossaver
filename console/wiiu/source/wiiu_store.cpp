#include "wiiu_store.hpp"

#include <cstdio>

namespace wiiu {

std::string fsa_path(const std::string& path) {
    size_t colon = path.find(":/");
    if (colon == std::string::npos) return path;
    return "/vol/" + path.substr(0, colon) + path.substr(colon + 1);
}

crossaver::Status Store::set_mode(const std::string& path) {
    FSError err = FSAChangeMode(fsa_, fsa_path(path).c_str(), static_cast<FSMode>(0x666));
    if (err != FS_ERROR_OK) {
        char buf[32];
        std::snprintf(buf, sizeof buf, "%d", int(err));
        return crossaver::fail("can't set permissions on " + path + " (FSA error " + buf + ")");
    }
    return crossaver::ok();
}

crossaver::Status Store::prepare_staged(const std::string& dir) {
    CXS_TRY(set_mode(dir));
    auto names = crossaver::fsutil::list(dir);
    if (!names.ok()) return names.error();
    for (const auto& n : *names) {
        std::string p = crossaver::fsutil::join(dir, n);
        if (crossaver::fsutil::is_dir(p)) {
            CXS_TRY(prepare_staged(p));
        } else {
            CXS_TRY(set_mode(p));
        }
    }
    return crossaver::ok();
}

crossaver::Status Store::after_commit() {
    FSError err = FSAFlushVolume(fsa_, ("/vol/" + volume_).c_str());
    if (err != FS_ERROR_OK) return crossaver::fail("the save was written, but flushing the volume failed");
    return crossaver::ok();
}

}  // namespace wiiu

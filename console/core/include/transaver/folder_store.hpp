// A save kept as ordinary folders: one folder per area. Used by the Wii U
// plugin (saves under /vol/storage_mlc01/usr/save) and by the native build.
//
// Replacing works like internal/savefs in Go: every area is written in full
// to "<folder>.transaver-new" first, and only when all of them are complete
// is each one swapped in through "<folder>.transaver-old". A crash during the
// swap is repaired by the next scan(). Only POSIX calls are used, so the
// same code runs on newlib's devoptab (Wii U, Switch) and on Linux.
#pragma once

#include <map>
#include <string>

#include "transaver/platform.hpp"

namespace transaver {

class FolderStore : public SaveStore {
public:
    // areas: "account" and/or "device" -> absolute folder path.
    explicit FolderStore(std::map<std::string, std::string> areas) : areas_(std::move(areas)) {}

    Result<std::vector<Entry>> scan() override;
    Result<std::unique_ptr<Reader>> open(const std::string& path) override;

    Status begin_replace() override;
    Result<std::unique_ptr<Writer>> create(const std::string& path, uint64_t size) override;
    Status commit_replace() override;
    void abort_replace() override;

private:
    Result<std::string> resolve(const std::string& path, bool staged) const;

    std::map<std::string, std::string> areas_;
    bool replacing_ = false;
};

// Small POSIX helpers, exposed for the platforms and the tests.
namespace fsutil {
bool exists(const std::string& p);
bool is_dir(const std::string& p);
Status mkdirs(const std::string& p);
Status remove_all(const std::string& p);
Status rename(const std::string& from, const std::string& to);
Status write_file(const std::string& p, const std::string& data);
Result<std::string> read_file(const std::string& p, size_t max = 1 << 20);
// Names in a folder, without "." and "..". Missing folder: empty list.
Result<std::vector<std::string>> list(const std::string& dir);
}  // namespace fsutil

}  // namespace transaver

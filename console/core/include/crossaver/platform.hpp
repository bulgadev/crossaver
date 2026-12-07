// What the engine needs from a platform. The Switch, the Wii U and the
// native test build each implement these; the engine itself never touches
// a file or a socket directly.
#pragma once

#include <cstddef>
#include <memory>
#include <string>
#include <vector>

#include "crossaver/manifest.hpp"
#include "crossaver/result.hpp"

namespace crossaver {

class Reader {
public:
    virtual ~Reader() = default;
    // Reads up to n bytes. 0 means end of data.
    virtual Result<size_t> read(void* buf, size_t n) = 0;
};

class Writer {
public:
    virtual ~Writer() = default;
    virtual Status write(const void* data, size_t n) = 0;
    // Called once after the last write. Failing here aborts the restore.
    virtual Status close() { return ok(); }
};

// One save (one game, one profile) on the device.
//
// Replacing a save is a transaction: begin_replace, create every file,
// then commit_replace. Until commit, the old save must stay what the game
// sees, and abort_replace must leave it untouched. The Switch gets this
// from its journaled save filesystem; folder-based platforms build the new
// save beside the old one and swap.
class SaveStore {
public:
    virtual ~SaveStore() = default;
    // Every file, hashed, with "account/" or "device/" paths.
    virtual Result<std::vector<Entry>> scan() = 0;
    virtual Result<std::unique_ptr<Reader>> open(const std::string& path) = 0;

    virtual Status begin_replace() = 0;
    // Creates the file (and its folders) inside the pending replacement.
    virtual Result<std::unique_ptr<Writer>> create(const std::string& path, uint64_t size) = 0;
    virtual Status commit_replace() = 0;
    virtual void abort_replace() = 0;
};

// Hashes everything a reader yields. Platforms use it in scan().
Result<std::string> hash_reader(Reader& r, uint64_t* size_out);

class Log {
public:
    virtual ~Log() = default;
    virtual void info(const std::string& msg) = 0;
    virtual void warn(const std::string& msg) = 0;
};

class NullLog : public Log {
public:
    void info(const std::string&) override {}
    void warn(const std::string&) override {}
};

}  // namespace crossaver

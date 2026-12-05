// A Log that appends to a file on the SD card, so a failed sync can be
// diagnosed after the fact. The file starts over once it passes 256 KiB.
#pragma once

#include <cstdio>
#include <string>

#include "transaver/platform.hpp"

namespace transaver {

class FileLog : public Log {
public:
    explicit FileLog(const std::string& path);
    ~FileLog() override;
    FileLog(const FileLog&) = delete;
    FileLog& operator=(const FileLog&) = delete;

    void info(const std::string& msg) override { line("info", msg); }
    void warn(const std::string& msg) override { line("warn", msg); }

private:
    void line(const char* level, const std::string& msg);
    std::FILE* f_ = nullptr;
};

}  // namespace transaver

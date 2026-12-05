// Appends to sdmc:/config/transaver/switch.log, so a failed sync can be
// diagnosed after the fact. The file is started over when it passes 256 KiB.
#pragma once

#include <cstdio>
#include <string>

#include "transaver/platform.hpp"

class FileLog : public transaver::Log {
public:
    FileLog();
    ~FileLog() override;
    void info(const std::string& msg) override { line("info", msg); }
    void warn(const std::string& msg) override { line("warn", msg); }

private:
    void line(const char* level, const std::string& msg);
    std::FILE* f_ = nullptr;
};

#include "transaver/file_log.hpp"

#include <sys/stat.h>

#include <ctime>

#include "transaver/folder_store.hpp"

namespace transaver {

FileLog::FileLog(const std::string& path) {
    size_t slash = path.find_last_of('/');
    if (slash != std::string::npos && !fsutil::mkdirs(path.substr(0, slash)).ok()) return;
    struct stat st;
    bool restart = stat(path.c_str(), &st) == 0 && st.st_size > 256 * 1024;
    f_ = std::fopen(path.c_str(), restart ? "w" : "a");
}

FileLog::~FileLog() {
    if (f_) std::fclose(f_);
}

void FileLog::line(const char* level, const std::string& msg) {
    if (!f_) return;
    std::time_t now = std::time(nullptr);
    char when[32];
    std::strftime(when, sizeof when, "%Y-%m-%d %H:%M:%S", std::localtime(&now));
    std::fprintf(f_, "%s %s %s\n", when, level, msg.c_str());
    std::fflush(f_);
}

}  // namespace transaver

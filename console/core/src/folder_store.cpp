#include "transaver/folder_store.hpp"

#include <cerrno>
#include <cstdio>
#include <cstring>

#include <dirent.h>
#include <sys/stat.h>
#include <unistd.h>

namespace transaver {
namespace {

constexpr char kNewSuffix[] = ".transaver-new";
constexpr char kOldSuffix[] = ".transaver-old";

Error os_error(const std::string& what, const std::string& path) {
    return fail(what + " " + path + ": " + std::strerror(errno));
}

class FileReader : public Reader {
public:
    explicit FileReader(FILE* f) : f_(f) {}
    ~FileReader() override { std::fclose(f_); }
    Result<size_t> read(void* buf, size_t n) override {
        size_t got = std::fread(buf, 1, n, f_);
        if (got == 0 && std::ferror(f_)) return fail("read failed");
        return got;
    }

private:
    FILE* f_;
};

class FileWriter : public Writer {
public:
    FileWriter(FILE* f, std::string path) : f_(f), path_(std::move(path)) {}
    ~FileWriter() override {
        if (f_) std::fclose(f_);
    }
    Status write(const void* data, size_t n) override {
        if (n > 0 && std::fwrite(data, 1, n, f_) != n) return os_error("write", path_);
        return ok();
    }
    Status close() override {
        FILE* f = f_;
        f_ = nullptr;
        if (std::fflush(f) != 0) {
            std::fclose(f);
            return os_error("flush", path_);
        }
#ifndef __WIIU__
        // The Wii U's FS layer flushes on close and has no fsync.
        fsync(fileno(f));
#endif
        if (std::fclose(f) != 0) return os_error("close", path_);
        return ok();
    }

private:
    FILE* f_;
    std::string path_;
};

// Finishes or undoes a swap cut short by a crash. See internal/savefs.
Status recover_swap(const std::string& root) {
    std::string old = root + kOldSuffix;
    if (fsutil::exists(old)) {
        if (!fsutil::exists(root)) {
            TSV_TRY(fsutil::rename(old, root));
        } else {
            TSV_TRY(fsutil::remove_all(old));
        }
    }
    return fsutil::remove_all(root + kNewSuffix);
}

}  // namespace

namespace fsutil {

std::string join(const std::string& dir, const std::string& name) {
    if (!dir.empty() && dir.back() == '/') return dir + name;
    return dir + "/" + name;
}

Status hash_tree(const std::string& root, const std::string& prefix, std::vector<Entry>& out) {
    auto names = list(root);
    if (!names.ok()) return names.error();
    for (const auto& name : *names) {
        std::string full = join(root, name);
        std::string rel = prefix + "/" + name;
        struct stat st;
        if (stat(full.c_str(), &st) != 0) return os_error("stat", full);
        if (S_ISDIR(st.st_mode)) {
            TSV_TRY(hash_tree(full, rel, out));
        } else if (S_ISREG(st.st_mode)) {
            auto r = open_reader(full);
            if (!r.ok()) return r.error();
            uint64_t size = 0;
            auto sum = hash_reader(**r, &size);
            if (!sum.ok()) return fail("hash " + full + ": " + sum.error().message);
            out.push_back(Entry{rel, size, *sum});
        }
        // Anything else (links, devices) is not part of a save.
    }
    return ok();
}

Result<std::unique_ptr<Reader>> open_reader(const std::string& p) {
    FILE* f = std::fopen(p.c_str(), "rb");
    if (!f) return os_error("open", p);
    return std::unique_ptr<Reader>(new FileReader(f));
}

Result<std::unique_ptr<Writer>> create_writer(const std::string& p) {
    size_t slash = p.find_last_of('/');
    if (slash != std::string::npos) TSV_TRY(mkdirs(p.substr(0, slash)));
    FILE* f = std::fopen(p.c_str(), "wb");
    if (!f) return os_error("create", p);
    return std::unique_ptr<Writer>(new FileWriter(f, p));
}

bool exists(const std::string& p) {
    struct stat st;
    return stat(p.c_str(), &st) == 0;
}

bool is_dir(const std::string& p) {
    struct stat st;
    return stat(p.c_str(), &st) == 0 && S_ISDIR(st.st_mode);
}

Status mkdirs(const std::string& p) {
    if (p.empty() || is_dir(p)) return ok();
    size_t slash = p.find_last_of('/');
    if (slash != std::string::npos && slash > 0) {
        std::string parent = p.substr(0, slash);
        // Stop at a device root such as "fs:" or "save:".
        if (parent.back() != ':') TSV_TRY(mkdirs(parent));
    }
    if (mkdir(p.c_str(), 0755) != 0 && errno != EEXIST) return os_error("mkdir", p);
    return ok();
}

Status remove_all(const std::string& p) {
    struct stat st;
    if (stat(p.c_str(), &st) != 0) return ok();
    if (S_ISDIR(st.st_mode)) {
        auto names = list(p);
        if (!names.ok()) return names.error();
        for (const auto& n : *names) TSV_TRY(remove_all(join(p, n)));
        if (rmdir(p.c_str()) != 0) return os_error("rmdir", p);
    } else if (unlink(p.c_str()) != 0) {
        return os_error("unlink", p);
    }
    return ok();
}

Status rename(const std::string& from, const std::string& to) {
    if (::rename(from.c_str(), to.c_str()) != 0) return os_error("rename to " + to + ":", from);
    return ok();
}

Status write_file(const std::string& p, const std::string& data) {
    size_t slash = p.find_last_of('/');
    if (slash != std::string::npos) TSV_TRY(mkdirs(p.substr(0, slash)));
    std::string tmp = p + ".tmp";
    auto w = create_writer(tmp);
    if (!w.ok()) return w.error();
    TSV_TRY((*w)->write(data.data(), data.size()));
    TSV_TRY((*w)->close());
    // rename() won't replace an existing file on every platform's devoptab.
    if (exists(p)) TSV_TRY(remove_all(p));
    return rename(tmp, p);
}

Result<std::string> read_file(const std::string& p, size_t max) {
    FILE* f = std::fopen(p.c_str(), "rb");
    if (!f) return os_error("open", p);
    FileReader r(f);
    std::string out;
    char buf[4096];
    for (;;) {
        auto n = r.read(buf, sizeof buf);
        if (!n.ok()) return n.error();
        if (*n == 0) break;
        out.append(buf, *n);
        if (out.size() > max) return fail(p + " is too large");
    }
    return out;
}

Result<std::vector<std::string>> list(const std::string& dir) {
    std::vector<std::string> out;
    DIR* d = opendir(dir.c_str());
    if (!d) {
        if (errno == ENOENT) return out;
        return os_error("open folder", dir);
    }
    while (struct dirent* e = readdir(d)) {
        std::string name = e->d_name;
        if (name != "." && name != "..") out.push_back(name);
    }
    closedir(d);
    return out;
}

}  // namespace fsutil

Result<std::vector<Entry>> FolderStore::scan() {
    std::vector<Entry> out;
    for (const auto& [area, root] : areas_) {
        TSV_TRY(recover_swap(root));
        TSV_TRY(fsutil::hash_tree(root, area, out));
    }
    return out;
}

Result<std::string> FolderStore::resolve(const std::string& path, bool staged) const {
    TSV_TRY(validate_path(path));
    size_t slash = path.find('/');
    auto it = areas_.find(path.substr(0, slash));
    if (it == areas_.end()) return fail("this save has no " + path.substr(0, slash) + " area");
    return it->second + (staged ? kNewSuffix : "") + path.substr(slash);
}

Result<std::unique_ptr<Reader>> FolderStore::open(const std::string& path) {
    auto p = resolve(path, false);
    if (!p.ok()) return p.error();
    return fsutil::open_reader(*p);
}

Status FolderStore::begin_replace() {
    for (const auto& [area, root] : areas_) {
        TSV_TRY(recover_swap(root));
        TSV_TRY(fsutil::mkdirs(root + kNewSuffix));
    }
    replacing_ = true;
    return ok();
}

Result<std::unique_ptr<Writer>> FolderStore::create(const std::string& path, uint64_t) {
    if (!replacing_) return fail("create outside a replace");
    auto p = resolve(path, true);
    if (!p.ok()) return p.error();
    return fsutil::create_writer(*p);
}

Status FolderStore::commit_replace() {
    if (!replacing_) return fail("commit outside a replace");
    for (const auto& [area, root] : areas_) {
        std::string staged = root + kNewSuffix;
        auto names = fsutil::list(staged);
        if (!names.ok()) return names.error();
        // Leave alone an area the save never had and the snapshot doesn't
        // fill: some games read an empty folder as "a save exists".
        if (names->empty() && !fsutil::exists(root)) {
            TSV_TRY(fsutil::remove_all(staged));
            continue;
        }
        TSV_TRY(prepare_staged(staged));
        std::string old = root + kOldSuffix;
        if (fsutil::exists(root)) TSV_TRY(fsutil::rename(root, old));
        TSV_TRY(fsutil::rename(staged, root));
        TSV_TRY(fsutil::remove_all(old));
    }
    replacing_ = false;
    return after_commit();
}

void FolderStore::abort_replace() {
    for (const auto& [area, root] : areas_) (void)recover_swap(root);
    replacing_ = false;
}

}  // namespace transaver

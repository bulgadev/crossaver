#include "nx_save.hpp"

#include <cinttypes>
#include <cstdio>
#include <cstring>
#include <memory>

#include "transaver/folder_store.hpp"

namespace nx {
namespace {

using transaver::fail;

constexpr char kAccountMount[] = "tsva";
constexpr char kDeviceMount[] = "tsvd";
constexpr char kAccountRoot[] = "tsva:/";
constexpr char kDeviceRoot[] = "tsvd:/";

std::string hex_result(::Result rc) {
    char buf[64];
    std::snprintf(buf, sizeof buf, "0x%" PRIX32 " (%" PRIu32 "-%04" PRIu32 ")", rc, 2000 + R_MODULE(rc),
                  R_DESCRIPTION(rc));
    return buf;
}

// A Writer that explains the one failure people will actually hit.
class JournalWriter : public transaver::Writer {
public:
    explicit JournalWriter(std::unique_ptr<transaver::Writer> inner) : inner_(std::move(inner)) {}
    transaver::Status write(const void* d, size_t n) override { return explain(inner_->write(d, n)); }
    transaver::Status close() override { return explain(inner_->close()); }

private:
    static transaver::Status explain(transaver::Status st) {
        if (st.ok()) return st;
        return fail(st.error().message +
                    ". If this save is large, it may not fit in the save's journal in one step; "
                    "nothing was changed.");
    }
    std::unique_ptr<transaver::Writer> inner_;
};

transaver::Status clear(const std::string& root) {
    auto names = transaver::fsutil::list(root);
    if (!names.ok()) return names.error();
    for (const auto& n : *names) TSV_TRY(transaver::fsutil::remove_all(transaver::fsutil::join(root, n)));
    return transaver::ok();
}

}  // namespace

std::string game_id(u64 app_id) {
    char buf[32];
    std::snprintf(buf, sizeof buf, "switch:%016" PRIX64, app_id);
    return buf;
}

// The legacy yuzu spelling: high 64 bits first, uppercase. A Switch user
// moved to Eden (by NAND dump) keeps the same folder name.
std::string user_id(AccountUid uid) {
    char buf[48];
    std::snprintf(buf, sizeof buf, "switch:%016" PRIX64 "%016" PRIX64, uid.uid[1], uid.uid[0]);
    return buf;
}

transaver::Result<std::vector<User>> list_users() {
    AccountUid uids[ACC_USER_LIST_SIZE];
    s32 count = 0;
    ::Result rc = accountListAllUsers(uids, ACC_USER_LIST_SIZE, &count);
    if (R_FAILED(rc)) return fail("can't list users: " + hex_result(rc));
    std::vector<User> out;
    for (s32 i = 0; i < count; i++) {
        User u{uids[i], user_id(uids[i]), ""};
        AccountProfile profile;
        if (R_SUCCEEDED(accountGetProfile(&profile, uids[i]))) {
            AccountProfileBase base{};
            if (R_SUCCEEDED(accountProfileGet(&profile, nullptr, &base)))
                u.nickname.assign(base.nickname, strnlen(base.nickname, sizeof base.nickname));
            accountProfileClose(&profile);
        }
        if (u.nickname.empty()) u.nickname = "user " + std::to_string(i + 1);
        out.push_back(std::move(u));
    }
    return out;
}

bool game_info(u64 app_id, std::string* title, std::string* version) {
    // About 140 KiB, mostly the icon; too big for the stack.
    auto data = std::make_unique<NsApplicationControlData>();
    u64 size = 0;
    if (R_FAILED(nsGetApplicationControlData(NsApplicationControlSource_Storage, app_id, data.get(), sizeof *data,
                                             &size)))
        return false;
    NacpLanguageEntry* entry = nullptr;
    if (title && R_SUCCEEDED(nacpGetLanguageEntry(&data->nacp, &entry)) && entry)
        title->assign(entry->name, strnlen(entry->name, sizeof entry->name));
    if (version)
        version->assign(data->nacp.display_version,
                        strnlen(data->nacp.display_version, sizeof data->nacp.display_version));
    return true;
}

transaver::Result<std::vector<Game>> list_games() {
    FsSaveDataInfoReader reader;
    ::Result rc = fsOpenSaveDataInfoReader(&reader, FsSaveDataSpaceId_User);
    if (R_FAILED(rc)) return fail("can't list saves: " + hex_result(rc));

    std::vector<Game> games;
    auto find = [&](u64 app) -> Game& {
        for (auto& g : games) {
            if (g.app_id == app) return g;
        }
        Game g;
        g.app_id = app;
        g.id = game_id(app);
        games.push_back(std::move(g));
        return games.back();
    };

    FsSaveDataInfo info;
    s64 total = 0;
    while (R_SUCCEEDED(fsSaveDataInfoReaderRead(&reader, &info, 1, &total)) && total > 0) {
        if (info.application_id == 0) continue;
        if (info.save_data_type == FsSaveDataType_Account) {
            find(info.application_id).users.push_back(info.uid);
        } else if (info.save_data_type == FsSaveDataType_Device) {
            find(info.application_id).has_device_save = true;
        }
    }
    fsSaveDataInfoReaderClose(&reader);

    for (auto& g : games) {
        if (!game_info(g.app_id, &g.title, &g.version) || g.title.empty()) g.title = g.id.substr(7);
    }
    return games;
}

transaver::Status SaveStore::mount() {
    if (account_ && !mounted_account_) {
        FsSaveDataAttribute attr{};
        attr.application_id = app_id_;
        attr.uid = uid_;
        attr.save_data_type = FsSaveDataType_Account;
        FsFileSystem fs;
        ::Result rc = fsOpenSaveDataFileSystem(&fs, FsSaveDataSpaceId_User, &attr);
        if (R_FAILED(rc))
            return fail("can't open the save " + hex_result(rc) + ". If the game is open, close it and sync again.");
        if (fsdevMountDevice(kAccountMount, fs) < 0) return fail("can't mount the save");
        mounted_account_ = true;
    }
    if (device_ && !mounted_device_) {
        FsSaveDataAttribute attr{};
        attr.application_id = app_id_;
        attr.save_data_type = FsSaveDataType_Device;
        FsFileSystem fs;
        ::Result rc = fsOpenSaveDataFileSystem(&fs, FsSaveDataSpaceId_User, &attr);
        if (R_FAILED(rc)) return fail("can't open the device save " + hex_result(rc));
        if (fsdevMountDevice(kDeviceMount, fs) < 0) return fail("can't mount the device save");
        mounted_device_ = true;
    }
    return transaver::ok();
}

void SaveStore::unmount() {
    if (mounted_account_) fsdevUnmountDevice(kAccountMount);
    if (mounted_device_) fsdevUnmountDevice(kDeviceMount);
    mounted_account_ = mounted_device_ = false;
}

transaver::Result<std::string> SaveStore::resolve(const std::string& path) const {
    TSV_TRY(transaver::validate_path(path));
    size_t slash = path.find('/');
    std::string area = path.substr(0, slash), rel = path.substr(slash + 1);
    if (area == transaver::kAreaAccount && account_) return std::string(kAccountRoot) + rel;
    if (area == transaver::kAreaDevice && device_) return std::string(kDeviceRoot) + rel;
    return fail("this game has no " + area + " save on this console");
}

transaver::Result<std::vector<transaver::Entry>> SaveStore::scan() {
    TSV_TRY(mount());
    std::vector<transaver::Entry> out;
    if (account_) TSV_TRY(transaver::fsutil::hash_tree(kAccountRoot, transaver::kAreaAccount, out));
    if (device_) TSV_TRY(transaver::fsutil::hash_tree(kDeviceRoot, transaver::kAreaDevice, out));
    return out;
}

transaver::Result<std::unique_ptr<transaver::Reader>> SaveStore::open(const std::string& path) {
    TSV_TRY(mount());
    auto p = resolve(path);
    if (!p.ok()) return p.error();
    return transaver::fsutil::open_reader(*p);
}

transaver::Status SaveStore::begin_replace() {
    TSV_TRY(mount());
    // Deleting inside the journal is invisible until commit.
    if (account_) TSV_TRY(clear(kAccountRoot));
    if (device_) TSV_TRY(clear(kDeviceRoot));
    replacing_ = true;
    return transaver::ok();
}

transaver::Result<std::unique_ptr<transaver::Writer>> SaveStore::create(const std::string& path, uint64_t) {
    if (!replacing_) return fail("create outside a replace");
    auto p = resolve(path);
    if (!p.ok()) return p.error();
    auto w = transaver::fsutil::create_writer(*p);
    if (!w.ok()) return w.error();
    return std::unique_ptr<transaver::Writer>(new JournalWriter(std::move(*w)));
}

transaver::Status SaveStore::commit_replace() {
    if (!replacing_) return fail("commit outside a replace");
    if (account_) {
        ::Result rc = fsdevCommitDevice(kAccountMount);
        if (R_FAILED(rc)) return fail("commit failed " + hex_result(rc) + "; the old save is unchanged");
    }
    if (device_) {
        ::Result rc = fsdevCommitDevice(kDeviceMount);
        if (R_FAILED(rc))
            return fail("the device save's commit failed " + hex_result(rc) +
                        (account_ ? "; the account save was already written, so sync again" : ""));
    }
    replacing_ = false;
    return transaver::ok();
}

void SaveStore::abort_replace() {
    // Closing a save filesystem without committing discards the journal.
    unmount();
    replacing_ = false;
}

}  // namespace nx

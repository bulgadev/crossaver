#include "sync.hpp"

#include <coreinit/filesystem_fsa.h>
#include <coreinit/time.h>
#include <mocha/mocha.h>
#include <nn/act.h>
#include <notifications/notifications.h>

#include <cinttypes>
#include <cstdio>
#include <cstdlib>
#include <malloc.h>
#include <map>
#include <string>
#include <vector>

#include "crossaver/client.hpp"
#include "crossaver/engine.hpp"
#include "crossaver/file_log.hpp"
#include "crossaver/folder_store.hpp"
#include "crossaver/http.hpp"
#include "crossaver/json.hpp"
#include "wiiu_store.hpp"

namespace wiiu {
namespace {

constexpr uint32_t kStackSize = 256 * 1024;
constexpr char kAccountsOnly[] = "user";
const char* const kVolumes[] = {"storage_mlc01", "storage_usb01", "storage_usb02"};
const char* const kHighIds[] = {"00050000", "00050002"};  // games, demos

void sleep_ms(uint32_t ms) { OSSleepTicks(OSMillisecondsToTicks(ms)); }

void notify(const std::string& text) { NotificationModule_AddInfoNotification(("crossaver: " + text).c_str()); }
void notify_error(const std::string& text) {
    NotificationModule_AddErrorNotification(("crossaver: " + text).c_str());
}

struct Config {
    std::string server;
    std::string token;
};

std::string config_path() { return std::string(kDataDir) + "/config.json"; }

Config load_config() {
    Config c;
    auto text = crossaver::fsutil::read_file(config_path(), 64 * 1024);
    if (!text.ok()) return c;
    auto v = crossaver::json::parse(*text);
    if (!v.ok()) return c;
    c.server = (*v)["server"].as_string();
    c.token = (*v)["token"].as_string();
    while (!c.server.empty() && c.server.back() == '/') c.server.pop_back();
    return c;
}

crossaver::Status save_config(const Config& c) {
    auto o = crossaver::json::Value::object();
    o.set("server", crossaver::json::Value::string(c.server));
    o.set("token", crossaver::json::Value::string(c.token));
    return crossaver::fsutil::write_file(config_path(), crossaver::json::write(o) + "\n");
}

struct Account {
    std::string folder;  // "80000001", the save folder name
    std::string id;      // "wiiu:80000001"
    std::string name;    // Mii name
};

std::string utf16_to_utf8(const int16_t* s, size_t max) {
    std::string out;
    for (size_t i = 0; i < max && s[i]; i++) {
        uint32_t c = uint16_t(s[i]);
        if (c < 0x80) {
            out += char(c);
        } else if (c < 0x800) {
            out += char(0xC0 | (c >> 6));
            out += char(0x80 | (c & 0x3F));
        } else {
            out += char(0xE0 | (c >> 12));
            out += char(0x80 | ((c >> 6) & 0x3F));
            out += char(0x80 | (c & 0x3F));
        }
    }
    return out;
}

std::vector<Account> accounts() {
    std::vector<Account> out;
    nn::act::Initialize();
    for (nn::act::SlotNo slot = 1; slot <= 12; slot++) {
        if (!nn::act::IsSlotOccupied(slot)) continue;
        char folder[16];
        std::snprintf(folder, sizeof folder, "%08" PRIx32, nn::act::GetPersistentIdEx(slot));
        int16_t mii[nn::act::MiiNameSize + 1] = {};
        std::string name;
        if (nn::act::GetMiiNameEx(mii, slot).IsSuccess()) name = utf16_to_utf8(mii, nn::act::MiiNameSize);
        out.push_back(Account{folder, std::string("wiiu:") + folder, name.empty() ? folder : name});
    }
    nn::act::Finalize();
    return out;
}

// <shortname_en> from meta.xml, for a readable title in the panel.
std::string meta_title(const std::string& save_dir) {
    auto xml = crossaver::fsutil::read_file(save_dir + "/meta/meta.xml", 256 * 1024);
    if (!xml.ok()) return "";
    size_t tag = xml->find("<shortname_en");
    if (tag == std::string::npos) return "";
    size_t start = xml->find('>', tag);
    size_t end = xml->find('<', start);
    if (start == std::string::npos || end == std::string::npos) return "";
    std::string raw = xml->substr(start + 1, end - start - 1), out;
    for (size_t i = 0; i < raw.size(); i++) {
        if (raw.compare(i, 5, "&amp;") == 0) { out += '&'; i += 4; }
        else if (raw.compare(i, 4, "&lt;") == 0) { out += '<'; i += 3; }
        else if (raw.compare(i, 4, "&gt;") == 0) { out += '>'; i += 3; }
        else if (raw[i] == '\n' || raw[i] == '\r') out += ' ';
        else out += raw[i];
    }
    return out;
}

std::string upper(std::string s) {
    for (auto& c : s) {
        if (c >= 'a' && c <= 'f') c = char(c - 'a' + 'A');
    }
    return s;
}

bool is_hex8(const std::string& s) {
    if (s.size() != 8) return false;
    for (char c : s) {
        if (!((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F'))) return false;
    }
    return true;
}

// Holds the Mocha mounts and the unlocked FSA client for one pass.
class Storage {
public:
    bool open() {
        if (Mocha_InitLibrary() != MOCHA_RESULT_SUCCESS) return false;
        mocha_ = true;
        fsa_ = FSAAddClient(nullptr);
        if (fsa_ < 0 || Mocha_UnlockFSClientEx(fsa_) != MOCHA_RESULT_SUCCESS) return false;
        for (const char* v : kVolumes) {
            if (Mocha_MountFS(v, nullptr, ("/vol/" + std::string(v)).c_str()) == MOCHA_RESULT_SUCCESS)
                mounted_.push_back(v);
        }
        return !mounted_.empty();
    }
    ~Storage() {
        for (const auto& v : mounted_) Mocha_UnmountFS(v.c_str());
        if (fsa_ >= 0) FSADelClient(fsa_);
        if (mocha_) Mocha_DeInitLibrary();
    }
    const std::vector<std::string>& volumes() const { return mounted_; }
    FSAClientHandle fsa() const { return fsa_; }

private:
    bool mocha_ = false;
    FSAClientHandle fsa_ = -1;
    std::vector<std::string> mounted_;
};

}  // namespace

void Worker::start() {
    if (joinable_) return;
    cancel_ = false;
    stack_ = memalign(16, kStackSize);
    if (!stack_) return;
    // Lower priority than the menu (higher number), on any core.
    if (!OSCreateThread(&thread_, &Worker::entry, 1, reinterpret_cast<char*>(this),
                        static_cast<char*>(stack_) + kStackSize, kStackSize, 20, OS_THREAD_ATTRIB_AFFINITY_ANY)) {
        free(stack_);
        stack_ = nullptr;
        return;
    }
    OSSetThreadName(&thread_, "crossaver sync");
    OSResumeThread(&thread_);
    joinable_ = true;
}

void Worker::stop() {
    if (!joinable_) return;
    cancel_ = true;
    int result = 0;
    OSJoinThread(&thread_, &result);
    free(stack_);
    stack_ = nullptr;
    joinable_ = false;
}

int Worker::entry(int, const char** argv) {
    reinterpret_cast<Worker*>(const_cast<char**>(argv))->run();
    return 0;
}

void Worker::run() {
    Config config = load_config();
    if (config.server.empty()) return;  // installed but not set up; see docs/wiiu-plugin.md
    crossaver::FileLog log(std::string(kDataDir) + "/log.txt");

    auto url = crossaver::parse_url(config.server);
    if (!url.ok()) {
        notify_error(url.error().message);
        return;
    }
    crossaver::SocketTransport transport(*url, 20);

    // The network may still be coming up right after boot.
    {
        crossaver::Client probe(transport, "");
        bool up = false;
        for (int i = 0; i < 12 && !cancelled(); i++) {
            if (probe.info().ok()) {
                up = true;
                break;
            }
            sleep_ms(5000);
        }
        if (!up) {
            if (!cancelled()) log.warn("server unreachable: " + config.server);
            return;
        }
    }

    if (config.token.empty()) {
        crossaver::Client client(transport, "");
        auto start = client.start_pair("Wii U", "console");
        if (!start.ok()) {
            notify_error("pairing failed: " + start.error().message);
            return;
        }
        uint64_t waited = 0, limit = uint64_t(start->expires_in) * 1000, step = uint64_t(start->interval) * 1000;
        uint64_t since_notice = 1 << 30;
        while (waited < limit && !cancelled()) {
            if (since_notice >= 20000) {
                if (start->link_url.empty())
                    notify("approve code " + start->code + " in the crossaver panel to link this Wii U");
                else
                    notify("to link this Wii U, open " + start->link_page() + " and type " + start->code);
                since_notice = 0;
            }
            sleep_ms(step);
            waited += step;
            since_notice += step;
            auto poll = client.poll_pair(start->poll_secret);
            if (!poll.ok()) {
                notify_error("pairing failed: " + poll.error().message);
                return;
            }
            if (poll->approved) {
                config.token = poll->token;
                if (!save_config(config).ok()) {
                    notify_error("paired, but the token couldn't be saved to the SD card");
                    return;
                }
                notify("linked. On the panel's Devices page, choose whose saves each account holds.");
                log.info("paired with " + config.server);
                break;
            }
        }
        if (config.token.empty()) return;
    }

    crossaver::Client client(transport, config.token);
    crossaver::Engine engine(client, log);

    std::vector<Account> accts = accounts();
    std::vector<crossaver::Profile> report;
    for (const auto& a : accts) report.push_back(crossaver::Profile{a.id, "Wii U · " + a.name});
    auto states = client.profiles(report);
    if (!states.ok()) {
        if (states.error().code == crossaver::errcode::kUnauthorized)
            notify_error("this Wii U was removed from the server; delete the token in config.json to pair again");
        else
            log.warn("profiles: " + states.error().message);
        return;
    }
    std::vector<Account> bound;
    for (const auto& a : accts) {
        for (const auto& st : *states) {
            if (st.id == a.id && st.bound) bound.push_back(a);
        }
    }
    if (bound.empty()) return;

    Storage storage;
    if (!storage.open()) {
        notify_error("can't open the Wii U's storage; is Mocha (Aroma) running?");
        return;
    }

    std::map<std::string, int> counts;
    std::vector<std::string> problems;
    for (const auto& volume : storage.volumes()) {
        for (const char* high : kHighIds) {
            std::string dir = volume + ":/usr/save/" + high;
            auto lows = crossaver::fsutil::list(dir);
            if (!lows.ok()) continue;
            for (const auto& low : *lows) {
                if (cancelled()) break;
                if (!is_hex8(low)) continue;
                std::string save_dir = dir + "/" + low;
                std::string game = "wiiu:" + std::string(high) + "-" + upper(low);
                std::string title = meta_title(save_dir);

                auto users = crossaver::fsutil::list(save_dir + "/" + kAccountsOnly);
                if (!users.ok()) continue;
                bool any_account = false;
                for (const auto& u : *users) any_account = any_account || is_hex8(u);
                bool has_common = crossaver::fsutil::is_dir(save_dir + "/user/common");

                for (const auto& a : bound) {
                    if (cancelled()) break;
                    std::string acct_dir = save_dir + "/user/" + a.folder;
                    bool has_account = crossaver::fsutil::is_dir(acct_dir);
                    // Like the Switch app: an account that never started the game
                    // here has no save to sync yet. See docs/wiiu-plugin.md.
                    bool device_only = !any_account && has_common;
                    if (!has_account && !device_only) continue;

                    Store save({{crossaver::kAreaAccount, acct_dir},
                                {crossaver::kAreaDevice, save_dir + "/user/common"}},
                               volume, storage.fsa());
                    auto out = engine.sync(crossaver::Target{game, title, a.id, "", &save});
                    std::string label = (title.empty() ? game : title);
                    if (!out.ok()) {
                        counts["error"]++;
                        problems.push_back(label + ": " + out.error().message);
                        log.warn(game + " " + a.id + ": " + out.error().message);
                        continue;
                    }
                    counts[out->action]++;
                    if (out->action == crossaver::action::kConflict)
                        problems.push_back(label + ": conflict, pick a side in the panel");
                    if (out->action != crossaver::action::kNone) log.info(game + " " + a.id + ": " + out->action);
                }
            }
        }
    }

    std::string summary;
    auto add = [&](const char* key, const char* word) {
        if (!counts[key]) return;
        summary += (summary.empty() ? "" : ", ") + std::to_string(counts[key]) + " " + word;
    };
    add(crossaver::action::kPush, "pushed");
    add(crossaver::action::kPull, "pulled");
    if (!summary.empty()) notify(summary);
    for (size_t i = 0; i < problems.size() && i < 3; i++) notify_error(problems[i]);
    if (problems.size() > 3) notify_error(std::to_string(problems.size() - 3) + " more problems; see wiiu/crossaver/log.txt");
}

}  // namespace wiiu

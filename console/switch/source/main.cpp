// crossaver for Nintendo Switch.
//
// Pairs with a crossaver server, then syncs every native save whose user is
// bound to a player on the server. One press of A syncs everything; see
// docs/switch-app.md for what happens and why.
#include <switch.h>

#include <algorithm>
#include <cstdio>
#include <map>
#include <set>
#include <string>
#include <vector>

#include "config.hpp"
#include "nx_save.hpp"
#include "crossaver/client.hpp"
#include "crossaver/engine.hpp"
#include "crossaver/file_log.hpp"
#include "crossaver/http.hpp"
#include "ui.hpp"

namespace {

constexpr char kVersion[] = "0.1.0";
constexpr int kListTop = 4;

struct Row {
    std::string status;
    const char* color;
    std::string game;
    std::string user;
    std::string detail;
};

struct UserState {
    nx::User user;
    bool bound = false;
    std::string player;
};

u64 now_ms() { return armTicksToNs(armGetSystemTick()) / 1000000; }

std::string device_name() {
    std::string name = "Switch";
    if (R_SUCCEEDED(setsysInitialize())) {
        SetSysDeviceNickName nick{};
        if (R_SUCCEEDED(setsysGetDeviceNickname(&nick)) && nick.nickname[0]) name = nick.nickname;
        setsysExit();
    }
    return name;
}

Row describe(const crossaver::Outcome& out) {
    namespace c = ui::color;
    namespace a = crossaver::action;
    if (out.action == a::kPush) return {"pushed", c::kGreen, "", "", "uploaded " + std::to_string(out.uploaded) + " file(s)"};
    if (out.action == a::kPull) return {"pulled", c::kCyan, "", "", "now holds the server's latest"};
    if (out.action == a::kNone) return {"in sync", c::kDim, "", "", ""};
    if (out.action == a::kConflict) return {"conflict", c::kYellow, "", "", "both saves kept; pick one in the panel"};
    if (out.action == a::kWait) return {"waiting", c::kYellow, "", "", "a conflict is open in the panel"};
    if (out.action == a::kUnbound) return {"unbound", c::kYellow, "", "", "bind this user in the panel"};
    return {out.action, c::kDim, "", "", ""};
}

class App {
public:
    explicit App(PadState* pad) : pad_(pad), config_(Config::load()) {}

    void run() {
        if (config_.paired()) refresh_users();
        while (appletMainLoop()) {
            if (!config_.paired()) {
                if (!setup()) return;
                refresh_users();
                continue;
            }
            draw_main();
            u64 k = wait_buttons();
            if (k == 0 || (k & HidNpadButton_Plus)) return;
            if (k & HidNpadButton_A) sync_all();
            if (k & HidNpadButton_Y) refresh_users();
            if (k & HidNpadButton_X) forget_server();
            if (k & HidNpadButton_AnyDown) scroll_++;
            if ((k & HidNpadButton_AnyUp) && scroll_ > 0) scroll_--;
        }
    }

private:
    // Blocks until a button is pressed. 0 means the app is being closed.
    u64 wait_buttons() {
        while (appletMainLoop()) {
            padUpdate(pad_);
            u64 k = padGetButtonsDown(pad_);
            if (k) return k;
            ui::present();
            svcSleepThread(16 * 1000000ULL);
        }
        return 0;
    }

    bool confirm(const std::string& question) {
        ui::clear();
        ui::header(config_.server);
        ui::at(6, 3);
        std::printf("%s", question.c_str());
        ui::footer("A yes   B no");
        ui::present();
        for (;;) {
            u64 k = wait_buttons();
            if (k == 0 || (k & HidNpadButton_B)) return false;
            if (k & HidNpadButton_A) return true;
        }
    }

    void message(const std::string& title, const std::string& body, const char* color) {
        ui::clear();
        ui::header(std::string("v") + kVersion);
        ui::at(5, 3);
        std::printf("%s%s%s", color, title.c_str(), ui::color::kReset);
        int row = 7;
        // Wrap the body at spaces; honour explicit newlines.
        size_t pos = 0;
        while (pos < body.size() && row < ui::kRows - 3) {
            size_t len = std::min<size_t>(ui::kCols - 6, body.size() - pos);
            size_t nl = body.find('\n', pos);
            if (nl != std::string::npos && nl < pos + len) {
                len = nl - pos;
            } else if (pos + len < body.size()) {
                size_t sp = body.rfind(' ', pos + len);
                if (sp != std::string::npos && sp > pos) len = sp - pos;
            }
            ui::at(row++, 3);
            std::printf("%s", body.substr(pos, len).c_str());
            pos += len;
            while (pos < body.size() && (body[pos] == ' ' || body[pos] == '\n')) pos++;
        }
        ui::footer("A continue");
        ui::present();
        for (;;) {
            u64 k = wait_buttons();
            if (k == 0 || (k & (HidNpadButton_A | HidNpadButton_B))) return;
        }
    }

    // First run: link to the hosted server, or one the person types.
    // Returns false to quit.
    bool setup() {
        for (;;) {
            std::string server = config_.server.empty() ? kDefaultServer : config_.server;
            ui::clear();
            ui::header(std::string("v") + kVersion);
            ui::at(5, 3);
            std::printf("%sLink this Switch to crossaver.%s", ui::color::kBold, ui::color::kReset);
            ui::at(8, 5);
            std::printf("Press A, then approve the code on your phone or computer.");
            ui::at(10, 5);
            std::printf("%sServer: %s%s", ui::color::kDim, server.c_str(), ui::color::kReset);
            ui::footer("A link   Y use your own server   + exit");
            ui::present();

            u64 k = wait_buttons();
            if (k == 0 || (k & HidNpadButton_Plus)) return false;
            if (k & HidNpadButton_Y) {
                std::string url = config_.server.empty() ? "http://" : config_.server;
                if (!ui::keyboard("Your crossaver server's address", url, &url)) continue;
                while (!url.empty() && url.back() == '/') url.pop_back();
                server = url;
            } else if (!(k & HidNpadButton_A)) {
                continue;
            }
            if (pair(server)) return true;
        }
    }

    bool pair(const std::string& server) {
        auto url = crossaver::parse_url(server);
        if (!url.ok()) {
            message("That address doesn't work", url.error().message, ui::color::kRed);
            return false;
        }
        crossaver::SocketTransport transport(*url, 10, tls_options());
        crossaver::Client client(transport, "");
        auto info = client.info();
        if (!info.ok()) {
            message("Can't reach the server",
                    info.error().message + "\n\nCheck the address, that the server is running, and that this "
                                           "Switch can reach it.",
                    ui::color::kRed);
            return false;
        }
        auto start = client.start_pair(device_name(), "console");
        if (!start.ok()) {
            message("Pairing failed", start.error().message, ui::color::kRed);
            return false;
        }

        u64 deadline = now_ms() + u64(start->expires_in) * 1000;
        u64 next_poll = now_ms() + u64(start->interval) * 1000;
        while (appletMainLoop() && now_ms() < deadline) {
            ui::clear();
            ui::header(server);
            ui::at(8, 3);
            if (start->link_url.empty()) {
                std::printf("Open the crossaver panel in a browser and approve this code:");
            } else {
                std::printf("On your phone or computer, open %s%s%s", ui::color::kBold, start->link_page().c_str(),
                            ui::color::kReset);
                ui::at(9, 3);
                std::printf("and type this code:");
            }
            std::string spaced;
            for (char ch : start->code) {
                spaced += ch;
                spaced += ' ';
            }
            ui::at(12, (ui::kCols - int(spaced.size())) / 2);
            std::printf("%s%s %s %s", ui::color::kBold, ui::color::kInverse, spaced.c_str(), ui::color::kReset);
            ui::at(16, 3);
            std::printf("%sWaiting for approval. The code expires in %llu min.%s", ui::color::kDim,
                        (unsigned long long)((deadline - now_ms()) / 60000 + 1), ui::color::kReset);
            ui::footer("B cancel");
            ui::present();

            padUpdate(pad_);
            if (padGetButtonsDown(pad_) & HidNpadButton_B) return false;
            if (now_ms() >= next_poll) {
                next_poll = now_ms() + u64(start->interval) * 1000;
                auto poll = client.poll_pair(start->poll_secret);
                if (!poll.ok()) {
                    message("Pairing failed", poll.error().message, ui::color::kRed);
                    return false;
                }
                if (poll->approved) {
                    config_.server = server;
                    config_.token = poll->token;
                    auto st = config_.save();
                    if (!st.ok()) {
                        message("Paired, but the settings couldn't be saved", st.error().message, ui::color::kRed);
                        config_ = Config{};
                        return false;
                    }
                    log_.info("paired with " + server);
                    message("Linked",
                            "Next, on the panel's Devices page, choose whose saves each user on this Switch holds. "
                            "Then press A here to sync.",
                            ui::color::kGreen);
                    return true;
                }
            }
            svcSleepThread(50 * 1000000ULL);
        }
        message("The code expired", "Start pairing again and approve the code within 10 minutes.", ui::color::kYellow);
        return false;
    }

    void forget_server() {
        if (!confirm("Forget " + config_.server + "? You'll need to pair again.")) return;
        Config empty;
        empty.server = config_.server;
        config_ = empty;
        (void)config_.save();
        users_.clear();
        rows_.clear();
        summary_.clear();
    }

    // Reports the users to the server and learns which are bound.
    void refresh_users() {
        users_.clear();
        auto users = nx::list_users();
        if (!users.ok()) {
            summary_ = users.error().message;
            return;
        }
        std::vector<crossaver::Profile> report;
        for (const auto& u : *users) {
            users_.push_back(UserState{u, false, ""});
            report.push_back(crossaver::Profile{u.id, "Switch · " + u.nickname});
        }
        auto url = crossaver::parse_url(config_.server);
        if (!url.ok()) return;
        crossaver::SocketTransport transport(*url, 10, tls_options());
        crossaver::Client client(transport, config_.token);
        auto states = client.profiles(report);
        if (!states.ok()) {
            server_error_ = states.error().message;
            if (states.error().code == crossaver::errcode::kUnauthorized)
                server_error_ = "This Switch was removed from the server. Press X and pair again.";
            return;
        }
        server_error_.clear();
        for (auto& us : users_) {
            for (const auto& st : *states) {
                if (st.id == us.user.id) {
                    us.bound = st.bound;
                    us.player = st.player;
                }
            }
        }
    }

    void progress(const std::string& what) {
        draw_main();
        ui::at(ui::kRows - 2, 3);
        std::printf("%s", ui::color::kCyan);
        ui::text(what, ui::kCols - 4, true);
        std::printf("%s", ui::color::kReset);
        ui::present();
    }

    void sync_all() {
        rows_.clear();
        scroll_ = 0;
        refresh_users();
        if (!server_error_.empty()) return;

        auto url = crossaver::parse_url(config_.server);
        if (!url.ok()) return;
        crossaver::SocketTransport transport(*url, 30, tls_options());
        crossaver::Client client(transport, config_.token);
        crossaver::Engine engine(client, log_);

        progress("Reading saves...");
        auto games = nx::list_games();
        if (!games.ok()) {
            summary_ = games.error().message;
            return;
        }

        // Holding HOME during a restore would leave the save mounted but
        // uncommitted; harmless, but confusing. Block it while we work.
        appletBeginBlockingHomeButton(0);
        std::map<std::string, int> counts;
        std::set<std::string> seen;  // game + user
        for (const auto& us : users_) {
            if (!us.bound) continue;
            for (const auto& g : *games) {
                bool has_account =
                    std::any_of(g.users.begin(), g.users.end(), [&](const AccountUid& u) {
                        return u.uid[0] == us.user.uid.uid[0] && u.uid[1] == us.user.uid.uid[1];
                    });
                bool device_only = g.users.empty() && g.has_device_save;
                if (!has_account && !device_only) continue;

                progress("Syncing " + g.title + " for " + us.user.nickname + "...");
                nx::SaveStore save(g.app_id, us.user.uid, has_account, g.has_device_save);
                auto out = engine.sync(crossaver::Target{g.id, g.title, us.user.id, g.version, &save});
                seen.insert(g.id + "/" + us.user.id);
                Row row;
                if (out.ok()) {
                    row = describe(*out);
                    counts[row.status]++;
                    if (out->action != crossaver::action::kNone)
                        log_.info(g.id + " " + us.user.id + ": " + out->action);
                } else {
                    row = Row{"error", ui::color::kRed, "", "", out.error().message};
                    counts["error"]++;
                    log_.warn(g.id + " " + us.user.id + ": " + out.error().message);
                }
                row.game = g.title;
                row.user = us.user.nickname;
                rows_.push_back(row);
            }

            // Games this player has on the server that have no save here.
            auto lines = client.lines(us.user.id);
            if (!lines.ok()) continue;
            for (const auto& l : *lines) {
                if (l.game.rfind("switch:", 0) != 0 || seen.count(l.game + "/" + us.user.id)) continue;
                u64 app = std::strtoull(l.game.c_str() + 7, nullptr, 16);
                std::string title;
                if (!nx::game_info(app, &title, nullptr)) continue;  // not installed here
                rows_.push_back(Row{"no save", ui::color::kYellow, title.empty() ? l.game : title,
                                    us.user.nickname, "start it once here, sync, then keep the server's side in the panel"});
                counts["no save"]++;
            }
        }
        appletEndBlockingHomeButton();

        // Problems first, then changes, then the rest.
        auto rank = [](const Row& r) {
            if (r.status == "error") return 0;
            if (r.status == "conflict" || r.status == "waiting" || r.status == "no save") return 1;
            if (r.status == "pushed" || r.status == "pulled") return 2;
            return 3;
        };
        std::stable_sort(rows_.begin(), rows_.end(), [&](const Row& a, const Row& b) { return rank(a) < rank(b); });

        summary_ = std::to_string(rows_.size()) + " saves";
        const char* order[] = {"pushed", "pulled", "in sync", "conflict", "waiting", "no save", "error"};
        std::string parts;
        for (const char* k : order) {
            if (!counts[k]) continue;
            parts += (parts.empty() ? "" : ", ") + std::to_string(counts[k]) + " " + k;
        }
        if (!parts.empty()) summary_ += ": " + parts;
    }

    void draw_main() {
        namespace c = ui::color;
        ui::clear();
        ui::header(config_.server);
        int row = kListTop;

        ui::at(row++, 3);
        std::printf("%sUsers%s", c::kBold, c::kReset);
        if (!server_error_.empty()) {
            ui::at(row++, 5);
            std::printf("%s", c::kRed);
            ui::text(server_error_, ui::kCols - 6);
            std::printf("%s", c::kReset);
        }
        for (const auto& us : users_) {
            ui::at(row++, 5);
            ui::text(us.user.nickname, 22, true);
            if (us.bound) {
                std::printf("%ssyncs as %s%s", c::kGreen, us.player.c_str(), c::kReset);
            } else if (server_error_.empty()) {
                std::printf("%snot synced: pick a player for it in the panel%s", c::kYellow, c::kReset);
            }
        }
        row++;

        ui::at(row++, 3);
        std::printf("%sLast sync%s  ", c::kBold, c::kReset);
        std::printf("%s", c::kDim);
        ui::text(summary_.empty() ? "Press A to sync." : summary_, ui::kCols - 16);
        std::printf("%s", c::kReset);
        row++;

        // Each result is one line, plus a dim line under it for any detail,
        // so error messages are readable rather than cut off.
        struct Line {
            const Row* row;
            bool detail;
        };
        std::vector<Line> lines;
        for (const auto& r : rows_) {
            lines.push_back({&r, false});
            if (!r.detail.empty()) lines.push_back({&r, true});
        }
        int visible = ui::kRows - 3 - row;
        int max_scroll = std::max(0, int(lines.size()) - visible);
        scroll_ = std::min(scroll_, max_scroll);
        for (int i = scroll_; i < int(lines.size()) && row < ui::kRows - 2; i++) {
            const Row& r = *lines[i].row;
            ui::at(row++, 3);
            if (lines[i].detail) {
                std::printf("%s", c::kDim);
                ui::at(row - 1, 14);
                ui::text(r.detail, ui::kCols - 15);
                std::printf("%s", c::kReset);
                continue;
            }
            std::printf("%s", r.color);
            ui::text(r.status, 9, true);
            std::printf("%s  ", c::kReset);
            ui::text(r.game, 46, true);
            std::printf("  ");
            ui::text(r.user, ui::kCols - 3 - 9 - 2 - 46 - 2 - 1);
        }

        std::string hints = "A sync   Y refresh users   X forget server   + exit";
        if (max_scroll > 0) hints = "A sync   Up/Down scroll   Y refresh   X forget server   + exit";
        ui::footer(hints);
        ui::present();
    }

    PadState* pad_;
    Config config_;
    crossaver::FileLog log_{std::string(kConfigDir) + "/switch.log"};
    std::vector<UserState> users_;
    std::vector<Row> rows_;
    std::string summary_;
    std::string server_error_;
    int scroll_ = 0;
};

}  // namespace

int main() {
    consoleInit(nullptr);
    padConfigureInput(1, HidNpadStyleSet_NpadStandard);
    PadState pad;
    padInitializeDefault(&pad);

    socketInitializeDefault();
    // HTTPS draws its randomness from csrng (see core/src/tls.cpp).
    csrngInitialize();
    accountInitialize(AccountServiceType_Application);
    nsInitialize();

    {
        App app(&pad);
        app.run();
    }

    nsExit();
    accountExit();
    csrngExit();
    socketExit();
    consoleExit(nullptr);
    return 0;
}

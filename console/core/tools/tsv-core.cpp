// tsv-core runs the console sync engine on a PC. It exists to test the C++
// core against a real server (see test/coreinterop) and to debug a server
// without a console at hand.
//
//   tsv-core pair <server-url> <name>
//   tsv-core sync <server-url> <token> <game> <profile> <account-dir> [<device-dir>]
//   tsv-core lines <server-url> <token> <profile>
//
// For https, TSV_CA_FILE names a PEM file of extra authorities to trust.
#include <chrono>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <fstream>
#include <map>
#include <sstream>
#include <thread>

#include "transaver/client.hpp"
#include "transaver/engine.hpp"
#include "transaver/folder_store.hpp"

using namespace transaver;

namespace {

class StderrLog : public Log {
public:
    void info(const std::string& m) override { std::fprintf(stderr, "%s\n", m.c_str()); }
    void warn(const std::string& m) override { std::fprintf(stderr, "warning: %s\n", m.c_str()); }
};

int die(const Error& e) {
    std::fprintf(stderr, "tsv-core: %s\n", e.message.c_str());
    return 1;
}

int usage() {
    std::fprintf(stderr,
                 "usage:\n"
                 "  tsv-core pair <server-url> <name>\n"
                 "  tsv-core sync <server-url> <token> <game> <profile> <account-dir> [<device-dir>]\n"
                 "  tsv-core lines <server-url> <token> <profile>\n");
    return 2;
}

}  // namespace

int main(int argc, char** argv) {
    if (argc < 3) return usage();
    std::string cmd = argv[1];
    auto url = parse_url(argv[2]);
    if (!url.ok()) return die(url.error());
    TlsOptions tls;
    if (const char* ca = std::getenv("TSV_CA_FILE")) {
        std::ifstream f(ca, std::ios::binary);
        if (!f) return die(fail(std::string("can't read ") + ca));
        std::stringstream ss;
        ss << f.rdbuf();
        tls.extra_ca_pem = ss.str();
    }
    SocketTransport transport(*url, 30, tls);

    if (cmd == "pair" && argc == 4) {
        Client c(transport, "");
        auto start = c.start_pair(argv[3], "console");
        if (!start.ok()) return die(start.error());
        if (start->link_url.empty())
            std::printf("approve this code in the panel: %s\n", start->code.c_str());
        else
            std::printf("approve this code at %s: %s\n", start->link_page().c_str(), start->code.c_str());
        std::fflush(stdout);
        auto deadline = std::chrono::steady_clock::now() + std::chrono::seconds(start->expires_in);
        while (std::chrono::steady_clock::now() < deadline) {
            std::this_thread::sleep_for(std::chrono::seconds(start->interval));
            auto poll = c.poll_pair(start->poll_secret);
            if (!poll.ok()) return die(poll.error());
            if (poll->approved) {
                std::printf("token=%s\n", poll->token.c_str());
                return 0;
            }
        }
        std::fprintf(stderr, "tsv-core: pairing code expired\n");
        return 1;
    }

    if (cmd == "sync" && (argc == 7 || argc == 8)) {
        Client c(transport, argv[3]);
        std::map<std::string, std::string> areas{{kAreaAccount, argv[6]}};
        if (argc == 8) areas[kAreaDevice] = argv[7];
        FolderStore save(areas);
        StderrLog log;
        Engine engine(c, log);
        auto out = engine.sync(Target{argv[4], "", argv[5], "", &save});
        if (!out.ok()) return die(out.error());
        std::printf("action=%s snapshot=%lld uploaded=%d\n", out->action.c_str(), (long long)out->snapshot,
                    out->uploaded);
        return 0;
    }

    if (cmd == "lines" && argc == 5) {
        Client c(transport, argv[3]);
        auto lines = c.lines(argv[4]);
        if (!lines.ok()) return die(lines.error());
        for (const auto& l : *lines)
            std::printf("%s %s\n", l.game.c_str(), l.has_head ? l.head.content_hash.c_str() : "-");
        return 0;
    }
    return usage();
}

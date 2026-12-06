// HTTPS for SocketTransport, with mbedTLS 2.28 (what devkitPro ships for
// the Switch and the Wii U, and what Debian and Ubuntu package).
//
// TLS 1.2, the server's certificate checked against Mozilla's authorities
// (src/ca_bundle.cpp) plus any the platform adds, and its name checked
// against the host. Randomness comes from mbedTLS's entropy sources: the
// OS on a PC, and mbedtls_hardware_poll on a console, which devkitPro's
// build implements (with csrng on the Switch, so the app has to start
// that service).
#ifdef TSV_TLS

#include <sys/socket.h>

#include <cerrno>
#include <cstdio>
#include <cstring>
#include <memory>
#include <mutex>

#include <mbedtls/ctr_drbg.h>
#include <mbedtls/entropy.h>
#include <mbedtls/error.h>
#include <mbedtls/net_sockets.h>
#include <mbedtls/ssl.h>
#include <mbedtls/x509_crt.h>

#include "net.hpp"

namespace transaver {

extern const char kCaBundle[];
extern const size_t kCaBundleSize;

namespace net {
namespace {

std::string mbed_error(int rc) {
    char buf[128];
    mbedtls_strerror(rc, buf, sizeof buf);
    return buf;
}

// The authorities, parsed once and shared by every connection; a
// connection keeps its chain alive while it uses it.
struct Chain {
    mbedtls_x509_crt crt;
    Chain() { mbedtls_x509_crt_init(&crt); }
    ~Chain() { mbedtls_x509_crt_free(&crt); }
    Chain(const Chain&) = delete;
    Chain& operator=(const Chain&) = delete;
};

Result<std::shared_ptr<Chain>> trusted(const std::string& extra) {
    static std::mutex mu;
    static std::shared_ptr<Chain> cached;
    static std::string cached_extra;
    std::lock_guard<std::mutex> lock(mu);
    if (cached && cached_extra == extra) return cached;

    auto chain = std::make_shared<Chain>();
    // A positive result counts certificates mbedTLS couldn't use (an
    // algorithm it lacks); the rest are loaded.
    int rc = mbedtls_x509_crt_parse(&chain->crt, reinterpret_cast<const unsigned char*>(kCaBundle), kCaBundleSize);
    if (rc < 0) return fail("https: the built-in certificate authorities can't be read: " + mbed_error(rc));
    if (!extra.empty()) {
        // PEM parsing needs the terminating NUL counted in the length.
        rc = mbedtls_x509_crt_parse(&chain->crt, reinterpret_cast<const unsigned char*>(extra.c_str()), extra.size() + 1);
        if (rc != 0) return fail("https: the extra certificate (ca.pem) can't be read: " + mbed_error(rc));
    }
    cached = chain;
    cached_extra = extra;
    return chain;
}

class TlsConn : public Conn {
public:
    TlsConn(Socket& sock, std::shared_ptr<Chain> chain) : fd_(sock.fd()), timeout_(sock.timeout()), chain_(std::move(chain)) {
        mbedtls_entropy_init(&entropy_);
        mbedtls_ctr_drbg_init(&drbg_);
        mbedtls_ssl_config_init(&conf_);
        mbedtls_ssl_init(&ssl_);
    }
    // No close_notify: every request asks the server to close the
    // connection after its answer, and sending one on a connection the
    // server already closed would only fail.
    ~TlsConn() override {
        mbedtls_ssl_free(&ssl_);
        mbedtls_ssl_config_free(&conf_);
        mbedtls_ctr_drbg_free(&drbg_);
        mbedtls_entropy_free(&entropy_);
    }

    Status handshake(const std::string& host) {
        static const char kPers[] = "transaver";
        int rc = mbedtls_ctr_drbg_seed(&drbg_, mbedtls_entropy_func, &entropy_,
                                       reinterpret_cast<const unsigned char*>(kPers), sizeof kPers - 1);
        if (rc != 0) return fail("https: no randomness to start a secure connection with: " + mbed_error(rc));
        rc = mbedtls_ssl_config_defaults(&conf_, MBEDTLS_SSL_IS_CLIENT, MBEDTLS_SSL_TRANSPORT_STREAM,
                                         MBEDTLS_SSL_PRESET_DEFAULT);
        if (rc != 0) return fail("https: " + mbed_error(rc));
        mbedtls_ssl_conf_min_version(&conf_, MBEDTLS_SSL_MAJOR_VERSION_3, MBEDTLS_SSL_MINOR_VERSION_3);  // TLS 1.2
        mbedtls_ssl_conf_authmode(&conf_, MBEDTLS_SSL_VERIFY_REQUIRED);
        mbedtls_ssl_conf_ca_chain(&conf_, &chain_->crt, nullptr);
        mbedtls_ssl_conf_rng(&conf_, mbedtls_ctr_drbg_random, &drbg_);
        rc = mbedtls_ssl_setup(&ssl_, &conf_);
        if (rc != 0) return fail("https: " + mbed_error(rc));
        // Sets the name sent to the server (SNI) and checked in its
        // certificate.
        rc = mbedtls_ssl_set_hostname(&ssl_, host.c_str());
        if (rc != 0) return fail("https: " + mbed_error(rc));
        mbedtls_ssl_set_bio(&ssl_, this, bio_send, bio_recv, nullptr);

        while ((rc = mbedtls_ssl_handshake(&ssl_)) != 0) {
            if (rc == MBEDTLS_ERR_SSL_WANT_READ || rc == MBEDTLS_ERR_SSL_WANT_WRITE) continue;
            if (!io_error_.empty()) return fail(io_error_);
            uint32_t flags = mbedtls_ssl_get_verify_result(&ssl_);
            if (rc == MBEDTLS_ERR_X509_CERT_VERIFY_FAILED && flags != 0) return fail(why_refused(flags, host));
            return fail("https: couldn't start a secure connection with " + host + ": " + mbed_error(rc));
        }
        return ok();
    }

    Status send_all(const char* p, size_t n) override {
        while (n > 0) {
            int w = mbedtls_ssl_write(&ssl_, reinterpret_cast<const unsigned char*>(p), n);
            if (w == MBEDTLS_ERR_SSL_WANT_READ || w == MBEDTLS_ERR_SSL_WANT_WRITE) continue;
            if (w <= 0) return fail(io_error_.empty() ? "https: send failed: " + mbed_error(w) : io_error_);
            p += w;
            n -= size_t(w);
        }
        return ok();
    }

    Result<size_t> read(char* buf, size_t n) override {
        for (;;) {
            int r = mbedtls_ssl_read(&ssl_, reinterpret_cast<unsigned char*>(buf), n);
            if (r == MBEDTLS_ERR_SSL_WANT_READ || r == MBEDTLS_ERR_SSL_WANT_WRITE) continue;
            // The server is done. Responses carry their length, so the
            // HTTP layer notices if a body was cut short.
            if (r == 0 || r == MBEDTLS_ERR_SSL_PEER_CLOSE_NOTIFY || r == MBEDTLS_ERR_SSL_CONN_EOF) return size_t(0);
            if (r < 0) return fail(io_error_.empty() ? "https: receive failed: " + mbed_error(r) : io_error_);
            return size_t(r);
        }
    }

private:
    static bool is_ip(const std::string& host) {
        if (host.find(':') != std::string::npos) return true;  // IPv6
        for (char c : host) {
            if ((c < '0' || c > '9') && c != '.') return false;
        }
        return true;
    }

    static std::string why_refused(uint32_t flags, const std::string& host) {
        std::string who = "https: the certificate of " + host;
        if (flags & (MBEDTLS_X509_BADCERT_EXPIRED | MBEDTLS_X509_BADCERT_FUTURE))
            return who + " isn't valid at this device's date and time. Check the clock.";
        if (flags & MBEDTLS_X509_BADCERT_CN_MISMATCH) {
            // mbedTLS 2.28 checks names only, never IP addresses.
            if (is_ip(host)) return "https: use the server's name, not its IP address: certificates for addresses can't be checked here.";
            return who + " is for another name. Use the name the certificate was made for.";
        }
        if (flags & MBEDTLS_X509_BADCERT_NOT_TRUSTED)
            return who + " isn't from an authority this device trusts. For a private one, add it as ca.pem.";
        if (flags & MBEDTLS_X509_BADCERT_REVOKED) return who + " was revoked.";
        char buf[512];
        mbedtls_x509_crt_verify_info(buf, sizeof buf, "", flags);
        std::string info = buf;
        while (!info.empty() && info.back() == '\n') info.pop_back();
        return who + " was refused: " + info;
    }

    // The socket under the TLS layer, with the same timeouts as plain HTTP.
    static int bio_send(void* ctx, const unsigned char* buf, size_t len) {
        auto* c = static_cast<TlsConn*>(ctx);
        auto st = wait_ready(c->fd_, true, c->timeout_);
        if (!st.ok()) {
            c->io_error_ = st.error().message;
            return MBEDTLS_ERR_NET_SEND_FAILED;
        }
        ssize_t w = ::send(c->fd_, buf, len, 0);
        if (w < 0 && errno == EINTR) return MBEDTLS_ERR_SSL_WANT_WRITE;
        if (w < 0) {
            c->io_error_ = std::string("https: send failed: ") + std::strerror(errno);
            return MBEDTLS_ERR_NET_SEND_FAILED;
        }
        return int(w);
    }

    static int bio_recv(void* ctx, unsigned char* buf, size_t len) {
        auto* c = static_cast<TlsConn*>(ctx);
        auto st = wait_ready(c->fd_, false, c->timeout_);
        if (!st.ok()) {
            c->io_error_ = st.error().message;
            return MBEDTLS_ERR_NET_RECV_FAILED;
        }
        ssize_t r = ::recv(c->fd_, buf, len, 0);
        if (r < 0 && errno == EINTR) return MBEDTLS_ERR_SSL_WANT_READ;
        if (r < 0) {
            c->io_error_ = std::string("https: receive failed: ") + std::strerror(errno);
            return MBEDTLS_ERR_NET_RECV_FAILED;
        }
        return int(r);
    }

    int fd_;
    int timeout_;
    std::shared_ptr<Chain> chain_;
    mbedtls_entropy_context entropy_;
    mbedtls_ctr_drbg_context drbg_;
    mbedtls_ssl_config conf_;
    mbedtls_ssl_context ssl_;
    std::string io_error_;
};

}  // namespace

Result<std::unique_ptr<Conn>> tls(Socket& sock, const std::string& host, const TlsOptions& opts) {
    auto chain = trusted(opts.extra_ca_pem);
    if (!chain.ok()) return chain.error();
    auto conn = std::make_unique<TlsConn>(sock, std::move(*chain));
    TSV_TRY(conn->handshake(host));
    return std::unique_ptr<Conn>(std::move(conn));
}

}  // namespace net
}  // namespace transaver

#endif  // TSV_TLS

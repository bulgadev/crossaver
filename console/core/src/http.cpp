#include "crossaver/http.hpp"

#include <cerrno>
#include <memory>
#include <cstring>

#include <netdb.h>
#include <netinet/in.h>
#include <sys/select.h>
#include <sys/socket.h>
#include <sys/time.h>
#include <unistd.h>

#include "net.hpp"

namespace crossaver {

const char kNoHttps[] = "this build can't use https; use http:// on your local network";

Result<Url> parse_url(const std::string& url) {
    Url u;
    std::string rest;
    if (url.compare(0, 7, "http://") == 0) {
        rest = url.substr(7);
    } else if (url.compare(0, 8, "https://") == 0) {
        if (!kHttpsSupported) return fail(kNoHttps);
        u.tls = true;
        u.port = 443;
        rest = url.substr(8);
    } else {
        return fail("server url must start with http:// or https://");
    }
    size_t slash = rest.find('/');
    std::string hostport = rest.substr(0, slash);
    if (slash != std::string::npos) {
        u.base_path = rest.substr(slash);
        while (!u.base_path.empty() && u.base_path.back() == '/') u.base_path.pop_back();
    }
    size_t colon = hostport.rfind(':');
    if (colon != std::string::npos && hostport.find(']') == std::string::npos) {
        std::string port = hostport.substr(colon + 1);
        if (port.empty() || port.size() > 5) return fail("bad port in " + url);
        unsigned long p = 0;
        for (char c : port) {
            if (c < '0' || c > '9') return fail("bad port in " + url);
            p = p * 10 + unsigned(c - '0');
        }
        if (p == 0 || p > 65535) return fail("bad port in " + url);
        u.port = uint16_t(p);
        u.host = hostport.substr(0, colon);
    } else {
        u.host = hostport;
    }
    if (u.host.empty()) return fail("no host in " + url);
    return u;
}

namespace {

// Buffered line and byte reading on top of a ByteSource.
class Buffered {
public:
    explicit Buffered(ByteSource& src) : src_(src) {}

    Result<std::string> line(size_t max = 8192) {
        std::string out;
        for (;;) {
            if (pos_ == len_) {
                auto n = fill();
                if (!n.ok()) return n.error();
                if (*n == 0) return fail("http: connection closed mid-header");
            }
            char c = buf_[pos_++];
            if (c == '\n') {
                if (!out.empty() && out.back() == '\r') out.pop_back();
                return out;
            }
            out += c;
            if (out.size() > max) return fail("http: header line too long");
        }
    }

    // Reads up to n bytes; 0 at end of stream.
    Result<size_t> some(char* dst, size_t n) {
        if (pos_ == len_) {
            auto f = fill();
            if (!f.ok()) return f.error();
            if (*f == 0) return size_t(0);
        }
        size_t take = len_ - pos_ < n ? len_ - pos_ : n;
        std::memcpy(dst, buf_ + pos_, take);
        pos_ += take;
        return take;
    }

private:
    Result<size_t> fill() {
        auto n = src_.read(buf_, sizeof buf_);
        if (!n.ok()) return n;
        pos_ = 0;
        len_ = *n;
        return *n;
    }

    ByteSource& src_;
    char buf_[16384];
    size_t pos_ = 0, len_ = 0;
};

std::string lower(std::string s) {
    for (auto& c : s) {
        if (c >= 'A' && c <= 'Z') c = char(c - 'A' + 'a');
    }
    return s;
}

class BodyOut {
public:
    BodyOut(Writer* sink, std::string& buf, size_t max) : sink_(sink), buf_(buf), max_(max) {}
    Status put(const char* p, size_t n) {
        if (sink_) return sink_->write(p, n);
        if (buf_.size() + n > max_) return fail("http: response too large");
        buf_.append(p, n);
        return ok();
    }

private:
    Writer* sink_;
    std::string& buf_;
    size_t max_;
};

Result<uint64_t> parse_uint(const std::string& s, int base) {
    if (s.empty() || s.size() > 16) return fail("http: bad number '" + s + "'");
    uint64_t v = 0;
    for (char c : s) {
        int d;
        if (c >= '0' && c <= '9') d = c - '0';
        else if (base == 16 && c >= 'a' && c <= 'f') d = c - 'a' + 10;
        else if (base == 16 && c >= 'A' && c <= 'F') d = c - 'A' + 10;
        else return fail("http: bad number '" + s + "'");
        v = v * uint64_t(base) + uint64_t(d);
    }
    return v;
}

}  // namespace

Result<HttpResponse> read_response(ByteSource& src, Writer* sink, size_t max_body) {
    Buffered in(src);
    auto status_line = in.line();
    if (!status_line.ok()) return status_line.error();
    // "HTTP/1.1 200 OK"
    if (status_line->compare(0, 5, "HTTP/") != 0 || status_line->size() < 12)
        return fail("http: bad status line: " + *status_line);
    auto code = parse_uint(status_line->substr(9, 3), 10);
    if (!code.ok()) return code.error();

    HttpResponse resp;
    resp.status = int(*code);
    bool chunked = false;
    bool have_length = false;
    uint64_t length = 0;
    for (;;) {
        auto h = in.line();
        if (!h.ok()) return h.error();
        if (h->empty()) break;
        size_t colon = h->find(':');
        if (colon == std::string::npos) continue;
        std::string name = lower(h->substr(0, colon));
        std::string value = h->substr(colon + 1);
        while (!value.empty() && value.front() == ' ') value.erase(0, 1);
        if (name == "content-length") {
            auto n = parse_uint(value, 10);
            if (!n.ok()) return n.error();
            length = *n;
            have_length = true;
        } else if (name == "transfer-encoding" && lower(value).find("chunked") != std::string::npos) {
            chunked = true;
        }
    }

    bool to_sink = sink != nullptr && resp.status >= 200 && resp.status < 300;
    BodyOut out(to_sink ? sink : nullptr, resp.body, max_body);
    char buf[8192];

    if (chunked) {
        for (;;) {
            auto size_line = in.line();
            if (!size_line.ok()) return size_line.error();
            std::string hex = size_line->substr(0, size_line->find(';'));
            auto n = parse_uint(hex, 16);
            if (!n.ok()) return n.error();
            if (*n == 0) {
                // Trailers, then the blank line.
                for (;;) {
                    auto t = in.line();
                    if (!t.ok()) return t.error();
                    if (t->empty()) break;
                }
                break;
            }
            uint64_t left = *n;
            while (left > 0) {
                auto got = in.some(buf, left < sizeof buf ? size_t(left) : sizeof buf);
                if (!got.ok()) return got.error();
                if (*got == 0) return fail("http: connection closed mid-chunk");
                CXS_TRY(out.put(buf, *got));
                left -= *got;
            }
            auto crlf = in.line();
            if (!crlf.ok()) return crlf.error();
        }
    } else if (have_length) {
        uint64_t left = length;
        while (left > 0) {
            auto got = in.some(buf, left < sizeof buf ? size_t(left) : sizeof buf);
            if (!got.ok()) return got.error();
            if (*got == 0) return fail("http: connection closed before the body ended");
            CXS_TRY(out.put(buf, *got));
            left -= *got;
        }
    } else if (resp.status != 204 && resp.status != 304) {
        // Body runs to the end of the connection.
        for (;;) {
            auto got = in.some(buf, sizeof buf);
            if (!got.ok()) return got.error();
            if (*got == 0) break;
            CXS_TRY(out.put(buf, *got));
        }
    }
    if (to_sink) CXS_TRY(sink->close());
    return resp;
}

namespace net {

// SO_RCVTIMEO would be simpler, but the Wii U's socket layer doesn't have
// it; select() works everywhere.
Status wait_ready(int fd, bool for_write, int timeout_s) {
    for (;;) {
        fd_set set;
        FD_ZERO(&set);
        FD_SET(fd, &set);
        timeval tv{};
        tv.tv_sec = timeout_s;
        int n = for_write ? ::select(fd + 1, nullptr, &set, nullptr, &tv) : ::select(fd + 1, &set, nullptr, nullptr, &tv);
        if (n > 0) return ok();
        if (n == 0) return fail("http: the server stopped responding");
        if (errno != EINTR) return fail(std::string("http: select failed: ") + std::strerror(errno));
    }
}

Socket::~Socket() {
    if (fd_ >= 0) ::close(fd_);
}

Status Socket::connect(const Url& url, int timeout) {
    addrinfo hints{};
    hints.ai_family = AF_UNSPEC;
    hints.ai_socktype = SOCK_STREAM;
    addrinfo* res = nullptr;
    std::string port = std::to_string(url.port);
    int rc = getaddrinfo(url.host.c_str(), port.c_str(), &hints, &res);
    if (rc != 0 || res == nullptr) return fail("http: cannot resolve " + url.host);
    Status st = fail("http: cannot connect to " + url.host + ":" + port);
    for (addrinfo* a = res; a != nullptr; a = a->ai_next) {
        int fd = ::socket(a->ai_family, a->ai_socktype, a->ai_protocol);
        if (fd < 0) continue;
        if (::connect(fd, a->ai_addr, a->ai_addrlen) == 0) {
            fd_ = fd;
            timeout_ = timeout;
            st = ok();
            break;
        }
        ::close(fd);
    }
    freeaddrinfo(res);
    return st;
}

namespace {

class PlainConn : public Conn {
public:
    explicit PlainConn(Socket& s) : fd_(s.fd()), timeout_(s.timeout()) {}

    Status send_all(const char* p, size_t n) override {
        while (n > 0) {
            CXS_TRY(wait_ready(fd_, true, timeout_));
            ssize_t w = ::send(fd_, p, n, 0);
            if (w < 0 && errno == EINTR) continue;
            if (w <= 0) return fail(std::string("http: send failed: ") + std::strerror(errno));
            p += w;
            n -= size_t(w);
        }
        return ok();
    }

    Result<size_t> read(char* buf, size_t n) override {
        for (;;) {
            CXS_TRY(wait_ready(fd_, false, timeout_));
            ssize_t r = ::recv(fd_, buf, n, 0);
            if (r < 0 && errno == EINTR) continue;
            if (r < 0) return fail(std::string("http: receive failed: ") + std::strerror(errno));
            return size_t(r);
        }
    }

private:
    int fd_;
    int timeout_;
};

}  // namespace

std::unique_ptr<Conn> plain(Socket& sock) { return std::make_unique<PlainConn>(sock); }

}  // namespace net

Result<HttpResponse> SocketTransport::send(const HttpRequest& req, Writer* sink) {
    net::Socket sock;
    CXS_TRY(sock.connect(url_, timeout_));
    std::unique_ptr<net::Conn> conn;
    if (url_.tls) {
#ifdef CXS_TLS
        auto c = net::tls(sock, url_.host, tls_);
        if (!c.ok()) return c.error();
        conn = std::move(*c);
#else
        return fail(kNoHttps);
#endif
    } else {
        conn = net::plain(sock);
    }

    uint64_t length = req.body_stream ? req.body_size : req.body.size();
    std::string head = req.method + " " + url_.base_path + req.path + " HTTP/1.1\r\n";
    head += "Host: " + url_.host;
    if (url_.port != (url_.tls ? 443 : 80)) head += ":" + std::to_string(url_.port);
    head += "\r\n";
    head += "Connection: close\r\n";
    head += "Content-Length: " + std::to_string(length) + "\r\n";
    for (const auto& [k, v] : req.headers) head += k + ": " + v + "\r\n";
    head += "\r\n";
    CXS_TRY(conn->send_all(head.data(), head.size()));

    if (req.body_stream) {
        char buf[16384];
        uint64_t sent = 0;
        for (;;) {
            auto n = req.body_stream->read(buf, sizeof buf);
            if (!n.ok()) return n.error();
            if (*n == 0) break;
            CXS_TRY(conn->send_all(buf, *n));
            sent += *n;
        }
        if (sent != length) return fail("http: body was shorter or longer than announced");
    } else if (!req.body.empty()) {
        CXS_TRY(conn->send_all(req.body.data(), req.body.size()));
    }

    return read_response(*conn, sink);
}

}  // namespace crossaver

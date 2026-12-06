// A minimal HTTP/1.1 client over BSD sockets.
//
// It does what the protocol needs and no more: one request per connection,
// Content-Length request bodies (buffered or streamed), and responses with
// Content-Length or chunked encoding. HTTPS goes through mbedTLS when the
// build defines TSV_TLS (see src/tls.cpp); without it, only http:// works.
#pragma once

#include <cstdint>
#include <string>
#include <utility>
#include <vector>

#include "transaver/platform.hpp"
#include "transaver/result.hpp"

namespace transaver {

struct HttpRequest {
    std::string method;
    std::string path;  // "/api/v1/sync"
    std::vector<std::pair<std::string, std::string>> headers;
    std::string body;
    // When set, the body is streamed from here instead of `body`.
    Reader* body_stream = nullptr;
    uint64_t body_size = 0;
};

struct HttpResponse {
    int status = 0;
    std::string body;  // empty when the body went to a sink
};

class Transport {
public:
    virtual ~Transport() = default;
    // Sends a request. If sink is set and the status is 2xx, the body is
    // streamed into it; otherwise it is collected into response.body.
    virtual Result<HttpResponse> send(const HttpRequest& req, Writer* sink) = 0;
};

struct Url {
    std::string host;
    uint16_t port = 80;
    std::string base_path;  // "" or "/prefix", no trailing slash
    bool tls = false;       // https://
};

#ifdef TSV_TLS
inline constexpr bool kHttpsSupported = true;
#else
inline constexpr bool kHttpsSupported = false;
#endif
extern const char kNoHttps[];

// What HTTPS trusts: Mozilla's certificate authorities, built in, and
// optionally more, such as the CA of a self-hosted server.
struct TlsOptions {
    std::string extra_ca_pem;  // PEM certificates; empty for none
};

Result<Url> parse_url(const std::string& url);

class SocketTransport : public Transport {
public:
    explicit SocketTransport(Url url, int timeout_seconds = 30, TlsOptions tls = {})
        : url_(std::move(url)), timeout_(timeout_seconds), tls_(std::move(tls)) {}
    Result<HttpResponse> send(const HttpRequest& req, Writer* sink) override;

private:
    Url url_;
    int timeout_;
    TlsOptions tls_;
};

// Response parsing, separate from the socket so it can be tested with
// canned bytes. `read` fills a buffer and returns 0 at end of stream.
class ByteSource {
public:
    virtual ~ByteSource() = default;
    virtual Result<size_t> read(char* buf, size_t n) = 0;
};

Result<HttpResponse> read_response(ByteSource& src, Writer* sink, size_t max_body = 8 << 20);

}  // namespace transaver

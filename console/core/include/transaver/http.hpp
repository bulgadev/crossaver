// A minimal HTTP/1.1 client over BSD sockets.
//
// It does what the protocol needs and no more: one request per connection,
// Content-Length request bodies (buffered or streamed), and responses with
// Content-Length or chunked encoding. Plain HTTP only, meant for a server
// on the home network; HTTPS needs a TLS stack and is left to a platform
// transport.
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
};

Result<Url> parse_url(const std::string& url);

class SocketTransport : public Transport {
public:
    explicit SocketTransport(Url url, int timeout_seconds = 30)
        : url_(std::move(url)), timeout_(timeout_seconds) {}
    Result<HttpResponse> send(const HttpRequest& req, Writer* sink) override;

private:
    Url url_;
    int timeout_;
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

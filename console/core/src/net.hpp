// Connections for SocketTransport: a plain socket, or TLS over one.
// Private to the core.
#pragma once

#include <cstddef>
#include <memory>
#include <string>

#include "crossaver/http.hpp"

namespace crossaver::net {

// Waits until fd can be read (or written).
Status wait_ready(int fd, bool for_write, int timeout_s);

class Socket {
public:
    Socket() = default;
    ~Socket();
    Socket(const Socket&) = delete;
    Socket& operator=(const Socket&) = delete;

    Status connect(const Url& url, int timeout);
    int fd() const { return fd_; }
    int timeout() const { return timeout_; }

private:
    int fd_ = -1;
    int timeout_ = 30;
};

// One request's connection: bytes out, and bytes in through ByteSource.
class Conn : public ByteSource {
public:
    virtual Status send_all(const char* p, size_t n) = 0;
};

std::unique_ptr<Conn> plain(Socket& sock);

#ifdef CXS_TLS
// Runs the TLS handshake on sock, checking the server's certificate
// against the built-in authorities and opts.extra_ca_pem, for host.
Result<std::unique_ptr<Conn>> tls(Socket& sock, const std::string& host, const TlsOptions& opts);
#endif

}  // namespace crossaver::net

"""Loopback HTTP proxy fixture. Answer one synthetic path, never forward requests."""

from socketserver import StreamRequestHandler, TCPServer


class Probe(StreamRequestHandler):
    timeout = 5

    def request_line(self):
        first = self.rfile.readline(1024)
        while self.rfile.readline(1024) not in (b"\r\n", b""):
            pass
        return first.split()[:2]

    def handle(self):
        if self.request_line() != [b"CONNECT", b"192.0.2.1:18080"]:
            return
        self.wfile.write(b"HTTP/1.1 200 OK\r\n\r\n")
        if self.request_line() == [b"GET", b"/probe"]:
            self.wfile.write(b"HTTP/1.1 200 OK\r\nContent-Length: 9\r\n\r\ncrown-304")


TCPServer.allow_reuse_address = True
with TCPServer(("127.0.0.1", 19081), Probe) as server:
    server.serve_forever()

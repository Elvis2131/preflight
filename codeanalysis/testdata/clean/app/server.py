import signal
import sys
from http.server import ThreadingHTTPServer, BaseHTTPRequestHandler


class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200)
        self.end_headers()


server = ThreadingHTTPServer(("0.0.0.0", 8080), Handler)


def stop(signum, frame):
    # Stop accepting, let in-flight requests finish, then exit.
    server.shutdown()
    server.server_close()
    sys.exit(0)


signal.signal(signal.SIGTERM, stop)
server.serve_forever()

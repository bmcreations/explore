package explore;

import android.net.LocalSocket;
import android.net.LocalSocketAddress;
import java.io.BufferedReader;
import java.io.IOException;
import java.io.InputStreamReader;
import java.io.OutputStream;
import java.nio.charset.StandardCharsets;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.function.Consumer;
import org.json.JSONException;
import org.json.JSONObject;

/** One open connection to explore: a JSON value per line, both ways. */
final class Wire {
    private final LocalSocket socket = new LocalSocket();
    private final ExecutorService out = Executors.newSingleThreadExecutor();

    /** heard gets every reply, and null once when the connection is gone, on a thread of its own. */
    Wire(String name, String token, Consumer<JSONObject> heard) {
        out.execute(() -> {
            try {
                socket.connect(new LocalSocketAddress(name, LocalSocketAddress.Namespace.ABSTRACT));
                write("GET /agent HTTP/1.1\r\nHost: explore\r\nConnection: Upgrade\r\nUpgrade: explore\r\nX-Explore-Token: " + token + "\r\n\r\n");
            } catch (IOException e) {
                Explore.log("connecting", e);
                heard.accept(null);
                return;
            }
            Thread in = new Thread(() -> listen(heard), "explore");
            in.setDaemon(true);
            in.start();
        });
    }

    private void listen(Consumer<JSONObject> heard) {
        try (BufferedReader r = new BufferedReader(new InputStreamReader(socket.getInputStream(), StandardCharsets.UTF_8))) {
            String line = r.readLine();
            if (line == null || !line.contains(" 101 ")) throw new IOException("refused: " + line);
            while (!line.isEmpty()) {
                if ((line = r.readLine()) == null) throw new IOException("closed while answering");
            }
            while ((line = r.readLine()) != null) heard.accept(new JSONObject(line));
        } catch (IOException | JSONException e) {
            Explore.log("listening", e);
        }
        heard.accept(null);
    }

    void send(JSONObject o) {
        out.execute(() -> {
            try {
                write(o + "\n");
            } catch (IOException e) {
                Explore.log("sending", e); // the listener notices too
            }
        });
    }

    private void write(String s) throws IOException {
        OutputStream o = socket.getOutputStream();
        o.write(s.getBytes(StandardCharsets.UTF_8));
        o.flush();
    }
}

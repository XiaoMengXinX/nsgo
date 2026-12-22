package dev.oneo.nsgo;

import java.nio.charset.StandardCharsets;

/**
 * Encodes EventFiles and EventPick data through Protocol's picked helpers so
 * Go's tests verify the Java encoder and Go's readFiles/readPicked decoders
 * end to end, including adversarial MIME types containing tabs and line breaks.
 */
public final class PickedCheck {
    public static void main(String[] args) throws Exception {
        StringBuilder data = new StringBuilder();
        for (int i = 0; i < args.length; ) {
            String kind = args[i++];
            switch (kind) {
                case "file": {
                    String name = args[i++];
                    String mime = args[i++];
                    String path = args[i++];
                    Protocol.appendPickedFile(data, name, mime, path);
                    break;
                }
                case "image": {
                    String name = args[i++];
                    String mime = args[i++];
                    int w = Integer.parseInt(args[i++]);
                    int h = Integer.parseInt(args[i++]);
                    long modified = Long.parseLong(args[i++]);
                    String content = args[i++];
                    Protocol.appendPickedImage(data, name, mime, w, h, modified, content);
                    break;
                }
                default:
                    throw new IllegalArgumentException("unknown picked check op: " + kind);
            }
        }
        System.out.write(data.toString().getBytes(StandardCharsets.UTF_8));
    }
}

package org.gtmods.manager;

import android.app.Activity;
import android.content.ActivityNotFoundException;
import android.content.ContentResolver;
import android.content.Context;
import android.content.Intent;
import android.content.UriPermission;
import android.database.Cursor;
import android.net.Uri;
import android.os.Build;
import android.os.ParcelFileDescriptor;
import android.provider.DocumentsContract;
import android.provider.DocumentsContract.Document;
import android.util.Log;

import java.io.FileNotFoundException;

/**
 * A game's user data folder (config.ini, mods/), which GT3 and GT4 Revisited keep in their private storage and show to
 * other apps through their documents provider (GT3DocumentsProvider). The player grants the folder once with the
 * system's folder picker; the mod installer (gtmodinstall-android) then reaches it through these calls, from native
 * code. A folder is its tree URI; paths inside it are "/"-separated names, "." for the folder itself. The provider's
 * document ids are "<root>/<path>", so a path's document needs no lookup.
 */
public final class GameFolders {
    private static final String TAG = "GTModManager";
    // open(2) flags, as the installer passes them (Linux values).
    private static final int O_ACCMODE = 3, O_WRONLY = 1, O_RDWR = 2, O_CREAT = 0100, O_EXCL = 0200, O_TRUNC = 01000;
    private static final int ENOENT = 2, EIO = 5, EEXIST = 17, ENOTDIR = 20, EINVAL = 22;

    private GameFolders() {}

    // --- the game's folder ---

    /** The game's documents provider authority: its package name and ".documents". */
    public static String authority(String gamePackage) {
        return gamePackage + ".documents";
    }

    /** Whether the game (its package) is installed. */
    public static boolean installed(Context c, String gamePackage) {
        try {
            c.getPackageManager().getPackageInfo(gamePackage, 0);
            return true;
        } catch (Exception e) {
            return false;
        }
    }

    // Android's own folder pickers (Google's build, and AOSP's): some phones' ROMs (Realme's for China, for one) send
    // the folder request to a file manager of their own, which neither opens at the game's folder nor lists other
    // apps' documents providers, so the game's folder cannot be chosen there.
    private static final String[] SYSTEM_PICKERS = {"com.google.android.documentsui", "com.android.documentsui"};

    /** The folder picker, opened at the game's folder: Android's own when the phone has it, else the phone's default. */
    public static Intent pickIntent(Context c, String gamePackage, String root) {
        Intent i = new Intent(Intent.ACTION_OPEN_DOCUMENT_TREE);
        i.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION | Intent.FLAG_GRANT_WRITE_URI_PERMISSION
                   | Intent.FLAG_GRANT_PERSISTABLE_URI_PERMISSION);
        if (Build.VERSION.SDK_INT >= 26)
            i.putExtra(DocumentsContract.EXTRA_INITIAL_URI, DocumentsContract.buildDocumentUri(authority(gamePackage), root));
        // (Only a picker that answers this request: a disabled or missing one leaves the phone's default.)
        for (String pkg : SYSTEM_PICKERS) {
            Intent own = new Intent(i).setPackage(pkg);
            try {
                if (own.resolveActivity(c.getPackageManager()) != null) {
                    Log.i(TAG, "Folder picker: " + pkg);
                    return own;
                }
            } catch (RuntimeException e) {
                Log.i(TAG, "Folder picker " + pkg + " not usable: " + e);
            }
        }
        return i;
    }

    /**
     * The picked folder (the picker's result intent) once it is kept, with a mods folder in it: its tree URI, or ""
     * when it is not the game's folder itself (its document id `root`).
     */
    public static String keep(Context c, Intent result, String gamePackage, String root) {
        Uri tree = result != null ? result.getData() : null;
        if (tree == null || !authority(gamePackage).equals(tree.getAuthority()))
            return "";
        try {
            if (!root.equals(DocumentsContract.getTreeDocumentId(tree)))
                return "";
        } catch (IllegalArgumentException e) {
            return "";
        }
        try {
            c.getContentResolver().takePersistableUriPermission(tree,
                Intent.FLAG_GRANT_READ_URI_PERMISSION | Intent.FLAG_GRANT_WRITE_URI_PERMISSION);
        } catch (SecurityException e) {
            Log.i(TAG, "Cannot keep " + tree + ": " + e);
            return "";
        }
        int mods = mkdir(c, tree.toString(), "mods");
        if (mods != 0 && mods != -EEXIST)
            return "";
        return tree.toString();
    }

    /** Whether the app still may write to the folder (the player can take the permission back). */
    public static boolean usable(Context c, String tree) {
        Uri uri = Uri.parse(tree);
        for (UriPermission p : c.getContentResolver().getPersistedUriPermissions()) {
            if (p.getUri().equals(uri) && p.isReadPermission() && p.isWritePermission())
                return stat(c, tree, ".") != null;
        }
        return false;
    }

    /** Shows a folder inside the game's folder in the Files app. */
    public static boolean view(Activity a, String tree, String path) {
        Intent i = new Intent(Intent.ACTION_VIEW);
        try {
            i.setDataAndType(document(tree, path), Document.MIME_TYPE_DIR);
            i.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION | Intent.FLAG_GRANT_WRITE_URI_PERMISSION);
            a.startActivity(i);
            return true;
        } catch (ActivityNotFoundException | SecurityException | IllegalArgumentException e) {
            Log.i(TAG, "No app shows " + tree + ": " + e);
            return false;
        }
    }

    // --- the player's disc images ---

    /** The file picker for a disc image (any file: providers rarely know a type for .iso or .chd). */
    public static Intent discIntent() {
        Intent i = new Intent(Intent.ACTION_OPEN_DOCUMENT);
        i.addCategory(Intent.CATEGORY_OPENABLE);
        i.setType("*/*");
        i.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION | Intent.FLAG_GRANT_PERSISTABLE_URI_PERMISSION);
        return i;
    }

    /** The picked disc image (the picker's result intent), kept readable: its URI, or "" when it cannot be kept. */
    public static String keepDisc(Context c, Intent result) {
        Uri uri = result != null ? result.getData() : null;
        if (uri == null)
            return "";
        try {
            c.getContentResolver().takePersistableUriPermission(uri, Intent.FLAG_GRANT_READ_URI_PERMISSION);
        } catch (SecurityException e) {
            Log.i(TAG, "Cannot keep " + uri + ": " + e);
            return "";
        }
        return uri.toString();
    }

    /** Whether a kept disc image is still there and readable. */
    public static boolean discUsable(Context c, String uri) {
        int fd = openDisc(c, uri);
        if (fd < 0)
            return false;
        try {
            ParcelFileDescriptor.adoptFd(fd).close();
        } catch (Exception e) {
        }
        return true;
    }

    /** A disc image's name, for the player. */
    public static String discName(Context c, String uri) {
        try (Cursor cursor = c.getContentResolver().query(Uri.parse(uri), new String[] {Document.COLUMN_DISPLAY_NAME},
                                                          null, null, null)) {
            if (cursor != null && cursor.moveToFirst())
                return cursor.getString(0);
        } catch (Exception e) {
        }
        return Uri.parse(uri).getLastPathSegment();
    }

    /** A read-only file descriptor of a disc image, which the caller owns; or -1. */
    public static int openDisc(Context c, String uri) {
        try {
            ParcelFileDescriptor fd = c.getContentResolver().openFileDescriptor(Uri.parse(uri), "r");
            return fd == null ? -1 : fd.detachFd();
        } catch (Exception e) {
            Log.i(TAG, "Cannot open " + uri + ": " + e);
            return -1;
        }
    }

    // --- the installer's file operations ---

    private static Uri document(String tree, String path) {
        Uri t = Uri.parse(tree);
        String id = DocumentsContract.getTreeDocumentId(t);
        if (!path.equals(".")) {
            for (String name : path.split("/")) {
                if (name.isEmpty() || name.equals(".") || name.equals(".."))
                    throw new IllegalArgumentException("Not a path in the folder: " + path);
            }
            id = id + "/" + path;
        }
        return DocumentsContract.buildDocumentUriUsingTree(t, id);
    }

    private static String parent(String path) {
        int slash = path.lastIndexOf('/');
        return slash < 0 ? "." : path.substring(0, slash);
    }

    private static String name(String path) {
        return path.substring(path.lastIndexOf('/') + 1);
    }

    /** "d" or "f", the size and the modification time (ms), space separated; null when there is nothing there. */
    public static String stat(Context c, String tree, String path) {
        String[] columns = {Document.COLUMN_MIME_TYPE, Document.COLUMN_SIZE, Document.COLUMN_LAST_MODIFIED};
        try (Cursor cursor = c.getContentResolver().query(document(tree, path), columns, null, null, null)) {
            if (cursor == null || !cursor.moveToFirst())
                return null;
            boolean dir = Document.MIME_TYPE_DIR.equals(cursor.getString(0));
            return (dir ? "d " : "f ") + cursor.getLong(1) + " " + cursor.getLong(2);
        } catch (Exception e) { // FileNotFoundException wrapped by the content resolver, IllegalArgumentException
            return null;
        }
    }

    /** One entry a line, "d <name>" or "f <name>"; null when the folder cannot be listed. */
    public static String list(Context c, String tree, String path) {
        Uri t = Uri.parse(tree);
        Uri dir;
        try {
            dir = DocumentsContract.buildChildDocumentsUriUsingTree(t, DocumentsContract.getDocumentId(document(tree, path)));
        } catch (IllegalArgumentException e) {
            return null;
        }
        String[] columns = {Document.COLUMN_DISPLAY_NAME, Document.COLUMN_MIME_TYPE};
        StringBuilder out = new StringBuilder();
        try (Cursor cursor = c.getContentResolver().query(dir, columns, null, null, null)) {
            if (cursor == null)
                return null;
            while (cursor.moveToNext()) {
                out.append(Document.MIME_TYPE_DIR.equals(cursor.getString(1)) ? "d " : "f ")
                   .append(cursor.getString(0)).append('\n');
            }
        } catch (Exception e) {
            return null;
        }
        return out.toString();
    }

    /** Creates a file or folder in its parent; its name must be free. 0 or a negated errno. */
    private static int create(Context c, String tree, String path, boolean dir) {
        if (stat(c, tree, path) != null)
            return -EEXIST;
        String up = stat(c, tree, parent(path));
        if (up == null)
            return -ENOENT;
        if (!up.startsWith("d"))
            return -ENOTDIR;
        try {
            Uri made = DocumentsContract.createDocument(c.getContentResolver(), document(tree, parent(path)),
                dir ? Document.MIME_TYPE_DIR : "application/octet-stream", name(path));
            if (made == null)
                return -EIO;
            // The provider gives a taken name another ("name (2)"); the name was free just now, but not if another
            // app made it meanwhile.
            if (!DocumentsContract.getDocumentId(made).equals(DocumentsContract.getDocumentId(document(tree, path)))) {
                DocumentsContract.deleteDocument(c.getContentResolver(), made);
                return -EEXIST;
            }
            return 0;
        } catch (Exception e) {
            Log.i(TAG, "Cannot create " + path + ": " + e);
            return -EIO;
        }
    }

    /** An open file descriptor for open(2) flags, which the caller owns; or a negated errno. */
    public static int open(Context c, String tree, String path, int flags) {
        String now = stat(c, tree, path);
        if (now != null && now.startsWith("d"))
            return -EINVAL;
        if ((flags & O_CREAT) != 0) {
            if (now != null && (flags & O_EXCL) != 0)
                return -EEXIST;
            if (now == null) {
                int made = create(c, tree, path, false);
                if (made != 0)
                    return made;
            }
        } else if (now == null) {
            return -ENOENT;
        }
        String mode;
        switch (flags & O_ACCMODE) {
            case O_WRONLY: mode = (flags & O_TRUNC) != 0 ? "wt" : "w"; break;
            case O_RDWR: mode = (flags & O_TRUNC) != 0 ? "rwt" : "rw"; break;
            default: mode = "r"; break;
        }
        try {
            ParcelFileDescriptor fd = c.getContentResolver().openFileDescriptor(document(tree, path), mode);
            if (fd == null)
                return -EIO;
            return fd.detachFd();
        } catch (FileNotFoundException e) {
            return -ENOENT;
        } catch (Exception e) {
            Log.i(TAG, "Cannot open " + path + ": " + e);
            return -EIO;
        }
    }

    /** Makes a folder; -EEXIST when the name is taken. */
    public static int mkdir(Context c, String tree, String path) {
        return create(c, tree, path, true);
    }

    /** Moves a file or folder to a free name, in the same folder or another. 0 or a negated errno. */
    public static int move(Context c, String tree, String from, String to) {
        if (stat(c, tree, from) == null)
            return -ENOENT;
        if (stat(c, tree, to) != null)
            return -EEXIST;
        ContentResolver r = c.getContentResolver();
        try {
            Uri source = document(tree, from);
            if (!parent(from).equals(parent(to))) {
                source = DocumentsContract.moveDocument(r, source, document(tree, parent(from)), document(tree, parent(to)));
                if (source == null)
                    return -EIO;
            }
            if (!name(from).equals(name(to)) && DocumentsContract.renameDocument(r, source, name(to)) == null)
                return -EIO;
            return 0;
        } catch (Exception e) {
            Log.i(TAG, "Cannot move " + from + " to " + to + ": " + e);
            return -EIO;
        }
    }

    /** Removes a file, or a folder with everything in it. 0 or a negated errno. */
    public static int remove(Context c, String tree, String path) {
        if (path.equals("."))
            return -EINVAL;
        if (stat(c, tree, path) == null)
            return -ENOENT;
        try {
            return DocumentsContract.deleteDocument(c.getContentResolver(), document(tree, path)) ? 0 : -EIO;
        } catch (Exception e) {
            Log.i(TAG, "Cannot remove " + path + ": " + e);
            return -EIO;
        }
    }
}

/* The Android mod installer library's callbacks (main.go). Paths are relative to the game's user data folder, with
 * "/" between names and "." for the folder itself. Errors are negated errno values (-ENOENT, -EEXIST, -EIO). */
#pragma once

typedef struct GtmmDocuments {
    void *context;
    /* 0, with the size, modification time (ms since 1970) and whether it is a folder; or an error. */
    int (*lstat)(void *context, const char *path, long long *size, long long *mtime, int *dir);
    /* A malloc'd list, one entry a line: "d <name>" or "f <name>"; NULL with *error set. */
    char *(*list)(void *context, const char *path, int *error);
    /* An open file descriptor the caller owns, for open(2) flags (O_RDONLY/O_WRONLY/O_RDWR, O_CREAT, O_EXCL,
       O_TRUNC); or an error. */
    int (*open)(void *context, const char *path, int flags);
    /* Makes a folder; -EEXIST when the name is taken. */
    int (*mkdir)(void *context, const char *path);
    /* Moves a file or folder to a free name, in the same folder or another. */
    int (*move)(void *context, const char *from, const char *to);
    /* Removes a file, or a folder with everything in it. */
    int (*remove)(void *context, const char *path);
    /* Runs the gtcarport converter with its arguments, one a line; its exit status, with its report (standard output
       and error) as malloc'd text in *output. NULL when the app has no converter. */
    int (*carport)(void *context, const char *arguments, char **output);
} GtmmDocuments;

#ifdef __cplusplus
extern "C" {
#endif
char *GtmmRun(char *request, GtmmDocuments *documents);
void GtmmFree(char *result);
#ifdef __cplusplus
}
#endif

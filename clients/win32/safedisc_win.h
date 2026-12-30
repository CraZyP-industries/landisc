#ifndef LANDISC_SAFEDISC_WIN_H
#define LANDISC_SAFEDISC_WIN_H
#define SD_CHECK_START  0
#define SD_CHECK_POLL   1
#define SD_CHECK_MANUAL 2
int sd_windows_supported(void);
int sd_installed(void);
void sd_check(const char *server, const char *ini, int mode);
void sd_shutdown(void);
#endif

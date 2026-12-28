/* Optional DOS client. Build with Open Watcom: wcl -bt=dos LANDISC.C
   Talks HTTP to landiscd /do. Example:
   LANDISC LOAD disc1 dos/doom2.iso
*/
#include <stdio.h>
#include <string.h>

int main(int argc, char **argv) {
    if (argc < 2) {
        printf("Usage: LANDISC LOAD slot image | EJECT slot\n");
        return 1;
    }
    printf("GET /do?action=%s", argv[1]);
    if (argc > 2) printf("&slot=%s", argv[2]);
    if (argc > 3) printf("&image=%s", argv[3]);
    printf(" HTTP/1.0\r\n\r\n");
    return 0;
}

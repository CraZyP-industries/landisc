/*
 * LanDisc Classic resources (Rez). Works with Retro68 Rez and Apple Rez.
 */

#include "Types.r"
#include "Menus.r"
#include "Windows.r"
#include "Dialogs.r"
#include "Processes.r"

resource 'MBAR' (128) {
    { 128, 129, 130, 131 }
};

resource 'MENU' (128) {
    20, textMenuProc,
    0x7FFFFFFD, enabled, apple,
    {
        "About LanDisc Classic...", noIcon, noKey, noMark, plain
    }
};

resource 'MENU' (129) {
    129, textMenuProc, allEnabled, enabled, "File",
    {
        "Server...", noIcon, "K", noMark, plain,
        "Choose _LANDISC Share...", noIcon, "O", noMark, plain,
        "-", noIcon, noKey, noMark, plain,
        "Quit", noIcon, "Q", noMark, plain
    }
};

resource 'MENU' (130) {
    130, textMenuProc, allEnabled, enabled, "Control",
    {
        "Load", noIcon, "L", noMark, plain,
        "Next Disc", noIcon, "N", noMark, plain,
        "Eject", noIcon, "E", noMark, plain,
        "-", noIcon, noKey, noMark, plain,
        "Refresh", noIcon, "R", noMark, plain,
        "Extensions Check...", noIcon, noKey, noMark, plain
    }
};

resource 'MENU' (131) {
    131, textMenuProc, allEnabled, enabled, "Apps",
    {
        "App Launcher...", noIcon, noKey, noMark, plain,
        "Detect Game Folder...", noIcon, "D", noMark, plain
    }
};

resource 'WIND' (128) {
    { 44, 12, 320, 580 },
    documentProc, visible, goAway, 0x0, "LanDisc Classic", noAutoCenter
};

resource 'ALRT' (128) {
    { 80, 60, 224, 456 }, 128,
    { OK, visible, sound1, OK, visible, sound1, OK, visible, sound1, OK, visible, sound1 },
    alertPositionMainScreen
};

resource 'DITL' (128) {
    {
        { 110, 306, 130, 376 }, Button { enabled, "OK" },
        { 10, 16, 102, 380 }, StaticText { disabled,
            "LanDisc Classic\n\nClient controller for LanDisc on System 7.0 through Mac OS 9.2.2.\nSupports HTTP API over Open Transport and MacTCP, with _LANDISC share fallback.\nCraZyP Productions" }
    }
};

resource 'ALRT' (129) {
    { 90, 70, 200, 430 }, 129,
    { OK, visible, sound1, OK, visible, sound1, OK, visible, sound1, OK, visible, sound1 },
    alertPositionMainScreen
};

resource 'DITL' (129) {
    {
        { 80, 280, 100, 346 }, Button { enabled, "OK" },
        { 10, 16, 72, 344 }, StaticText { disabled, "^0" }
    }
};

/* Extensions Check */
resource 'DLOG' (128) {
    { 50, 30, 380, 500 }, dBoxProc, visible, noGoAway, 0x0, 128, "Classic Mac Extensions Check", alertPositionMainScreen
};

resource 'DITL' (128) {
    {
        { 300, 380, 320, 456 }, Button { enabled, "OK" },
        { 10, 12, 292, 458 }, UserItem { disabled },
        { 300, 12, 320, 164 }, Button { enabled, "Download Missing..." }
    }
};

/* App Launcher */
resource 'DLOG' (129) {
    { 80, 60, 250, 460 }, dBoxProc, visible, noGoAway, 0x0, 129, "LanDisc App Launcher", alertPositionMainScreen
};

resource 'DITL' (129) {
    {
        { 138, 300, 158, 386 }, Button { enabled, "Load & Launch..." },
        { 138, 14, 158, 84 }, Button { enabled, "Cancel" },
        { 10, 12, 128, 388 }, UserItem { disabled },
        { 138, 196, 158, 290 }, Button { enabled, "Load Only" }
    }
};

/* Choose share volume */
resource 'DLOG' (130) {
    { 70, 60, 300, 400 }, dBoxProc, visible, noGoAway, 0x0, 130, "Choose _LANDISC Share", alertPositionMainScreen
};

resource 'DITL' (130) {
    {
        { 198, 250, 218, 326 }, Button { enabled, "Use" },
        { 198, 164, 218, 240 }, Button { enabled, "Cancel" },
        { 34, 14, 160, 326 }, UserItem { disabled },
        { 10, 14, 28, 326 }, StaticText { disabled, "Volumes that hold STATUS.TXT and COMMAND.TXT:" },
        { 170, 14, 190, 200 }, CheckBox { enabled, "Show all mounted volumes" }
    }
};

/* Server Settings */
resource 'DLOG' (131) {
    { 64, 54, 266, 446 }, dBoxProc, visible, noGoAway, 0x0, 131, "LanDisc Server Settings", alertPositionMainScreen
};

resource 'DITL' (131) {
    {
        { 168, 274, 188, 376 }, Button { enabled, "Save & Test" },
        { 168, 186, 188, 262 }, Button { enabled, "Cancel" },
        { 14, 16, 30, 110 }, StaticText { disabled, "Server Host/IP:" },
        { 12, 116, 30, 374 }, EditText { enabled, "" },
        { 42, 16, 58, 110 }, StaticText { disabled, "HTTP Port:" },
        { 40, 116, 58, 186 }, EditText { enabled, "8080" },
        { 70, 16, 86, 110 }, StaticText { disabled, "Password:" },
        { 68, 116, 86, 374 }, EditText { enabled, "" },
        { 100, 16, 118, 374 }, CheckBox { enabled, "Use _LANDISC share only (skip HTTP)" },
        { 128, 16, 158, 374 }, StaticText { disabled, "^0" }
    }
};

resource 'SIZE' (-1) {
    reserved, acceptSuspendResumeEvents, reserved, canBackground,
    doesActivateOnFGSwitch, backgroundAndForeground, dontGetFrontClicks,
    ignoreChildDiedEvents, is32BitCompatible, notHighLevelEventAware,
    onlyLocalHLEvents, notStationeryAware, dontUseTextEditServices,
    reserved, reserved, reserved,
    1024 * 1024,
    768 * 1024
};

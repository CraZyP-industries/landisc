/*
 * landisccd.r - Rez resources for LanDiscCD (Classic Mac OS CD-ROM driver)
 * MIT License - CraZyP Productions
 */

#include "Types.r"

resource 'DLOG' (128, "LanDisc CD-ROM") {
    {60, 80, 250, 440},
    dBoxProc,
    invisible,
    noGoAway,
    0x0,
    128,
    "LanDisc CD-ROM Driver",
    centerMainScreen
};

resource 'DITL' (128) {
    {
        /* 1: Mount button */
        {150, 260, 172, 344}, Button { enabled, "Mount" },
        /* 2: Eject button */
        {150, 166, 172, 248}, Button { enabled, "Eject" },
        /* 3: Quit button */
        {150, 16,  172, 98},  Button { enabled, "Quit" },
        /* 4: Server IP edit text */
        {20,  110, 38,  340}, EditText { enabled, "192.168.1.50" },
        /* 5: UDP Port edit text */
        {50,  110, 68,  200}, EditText { enabled, "2002" },
        /* 6: Slot edit text */
        {80,  110, 98,  240}, EditText { enabled, "disc1" },
        /* 7: Status text */
        {114, 16,  136, 344}, StaticText { disabled, "Ready." },
        /* 8..10: Labels */
        {22,  16,  38,  104}, StaticText { disabled, "Server IP:" },
        {52,  16,  68,  104}, StaticText { disabled, "UDP Port:" },
        {82,  16,  98,  104}, StaticText { disabled, "Slot Name:" }
    }
};

resource 'SIZE' (-1) {
    reserved,
    acceptSuspendResumeEvents,
    reserved,
    canBackground,
    multiFinderAware,
    backgroundAndForeground,
    dontGetFrontClicks,
    ignoreChildDiedEvents,
    is32BitCompatible,
    notHighLevelEventAware,
    onlyLocalHLEvents,
    notStationeryAware,
    dontUseTextEditServices,
    reserved,
    reserved,
    reserved,
    512 * 1024,
    256 * 1024
};

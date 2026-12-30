#ifndef LANDISCTRAY_RESOURCE_H
#define LANDISCTRAY_RESOURCE_H

#define IDD_MAIN            100
#define IDC_SERVER_URL      101
#define IDC_BTN_CONNECT     102
#define IDC_SLOT_COMBO      103
#define IDC_BTN_LOAD        104
#define IDC_BTN_EJECT       105
#define IDC_SEARCH_EDIT     106
#define IDC_LIB_LIST        107
#define IDC_RULES_LIST      108
#define IDC_RULE_EXE        109
#define IDC_RULE_ISO        110
#define IDC_BTN_RULE_ADD    111
#define IDC_BTN_RULE_DEL    112
#define IDC_MAIN_STATUS     113
#define IDC_CHK_WATCH       114
#define IDC_BTN_DRIVERS     115

#define IDD_DRIVERS         200
#define IDC_DRV_REPORT      201
#define IDC_BTN_OPEN_GUIDE  202

#define WM_TRAYICON         (WM_APP + 1)
#define TIMER_WATCHER       1

#define IDM_OPEN_MAIN       3001
#define IDM_TOGGLE_WATCH    3002
#define IDM_DRIVER_CHECK    3003
#define IDM_REFRESH         3004
#define IDM_EXIT            3005
#define IDM_SAFEDISC_CHECK  3006

/* Dynamic tray menu ranges:
 *   4000..4015 : Eject slot[i]
 *   5000..5999 : Load slot (id-5000)/64, lib index (id-5000)%64
 */
#define IDM_EJECT_BASE      4000
#define IDM_LOAD_BASE       5000
#define IDM_LOAD_STRIDE     64

#endif

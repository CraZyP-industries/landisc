/*
 * LanDisc SafeDisc compatibility shim (EXPERIMENTAL): coexistence policy.
 * Portable, no Windows headers, so it can be unit tested on Linux.
 * MIT License. Copyright (c) 2026 CraZyP Industries LLC.
 */
#ifndef SDC_POLICY_H
#define SDC_POLICY_H

typedef enum {
    SDC_MODE_OBSERVE = 0, /* record requests, never change any result */
    SDC_MODE_PASSIVE      /* another shim is present: record nothing, touch nothing */
} sdc_mode;

typedef struct {
    int safediscshim_installed; /* SafeDiscShim found in uninstall entries */
    int safediscshim_module;    /* a SafeDiscShim module is loaded in this process */
    int other_secdrv_shim;      /* another known secdrv helper detected (reserved) */
    int user_force_observe;     /* user passed --observe-anyway */
} sdc_env;

/* Decide the mode. Any sign of another shim means passive, unless the user
 * explicitly asked to observe anyway. Even then we only observe. */
sdc_mode sdc_choose_mode(const sdc_env *env);

const char *sdc_mode_name(sdc_mode m);

/* Case-insensitive check whether an uninstall DisplayName belongs to SafeDiscShim. */
int sdc_name_is_safediscshim(const char *display_name);

/* Case-insensitive check whether a loaded module file name belongs to SafeDiscShim. */
int sdc_module_is_safediscshim(const char *module_name);

#endif

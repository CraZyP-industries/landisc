/*
 * LanDisc SafeDisc compatibility shim (EXPERIMENTAL): coexistence policy.
 * MIT License. Copyright (c) 2026 CraZyP Industries LLC.
 */
#include "sdc_policy.h"
#include <stddef.h>

static char lower(char c)
{
    return (c >= 'A' && c <= 'Z') ? (char)(c - 'A' + 'a') : c;
}

/* Case-insensitive substring search. */
static int contains_ci(const char *hay, const char *needle)
{
    size_t i, j;
    if (!hay || !needle || !*needle) return 0;
    for (i = 0; hay[i]; i++) {
        for (j = 0; needle[j] && hay[i + j] && lower(hay[i + j]) == lower(needle[j]); j++) {}
        if (!needle[j]) return 1;
        if (!hay[i + j]) return 0;
    }
    return 0;
}

static const char *base_name(const char *path)
{
    const char *b = path;
    if (!path) return "";
    for (; *path; path++)
        if (*path == '\\' || *path == '/') b = path + 1;
    return b;
}

int sdc_name_is_safediscshim(const char *display_name)
{
    return contains_ci(display_name, "safediscshim") || contains_ci(display_name, "safedisc shim");
}

int sdc_module_is_safediscshim(const char *module_name)
{
    return contains_ci(base_name(module_name), "safediscshim");
}

sdc_mode sdc_choose_mode(const sdc_env *env)
{
    if (!env) return SDC_MODE_PASSIVE;
    if ((env->safediscshim_installed || env->safediscshim_module || env->other_secdrv_shim) &&
        !env->user_force_observe)
        return SDC_MODE_PASSIVE;
    return SDC_MODE_OBSERVE;
}

const char *sdc_mode_name(sdc_mode m)
{
    return m == SDC_MODE_PASSIVE ? "passive" : "observe";
}

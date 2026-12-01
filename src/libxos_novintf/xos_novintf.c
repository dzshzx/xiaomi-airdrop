// SPDX-License-Identifier: GPL-3.0-only
/*
 * Minimal LD_PRELOAD shim for DomesticXOsComm.
 *
 * Android servicemanager enforces VINTF XML manifest declaration only when
 * a binder carries VINTF stability (marked via AIBinder_markVintfStability).
 * On Xiaomi devices whose stock /vendor/etc/vintf/manifest lacks an entry
 * for com.domestic.xoscomm, overriding this symbol to a no-op lets
 * DomesticXOsComm register at default SYSTEM stability at runtime without
 * modifying /vendor or flashing any partition.
 */
__attribute__((visibility("default")))
void AIBinder_markVintfStability(void *binder)
{
	(void)binder;
}

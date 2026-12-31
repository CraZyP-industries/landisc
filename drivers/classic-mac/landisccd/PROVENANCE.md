# Clean-Room Provenance — LanDisc Classic Mac OS CD-ROM Driver

This driver (`.LanDiscCD`) is an original, clean-room MIT-licensed implementation written for CraZyP LanDisc.

## Public Documentation Sources Used

1. **Apple Computer, Inc., *Inside Macintosh: Devices* (Addison-Wesley, 1994)**
   - Chapter 1 (*Device Manager*): `DRVR` resource header layout, driver flags (`dReadEnable`, `dCtlEnable`, `dStatEnable`, `dNeedTime`, `dNeedLock`), `Open` / `Prime` / `Control` / `Status` / `Close` routines, Unit Table installation (`DrvrInstallRsrvMem`, `OpenDriver`), and periodic `accRun` (`csCode = 65`).
   - Chapter 2 (*Slot Manager* & *Disk Driver* conventions): Drive Queue (`DrvQEl`), 4-byte status flags prefix (`writeProt`, `diskInPlace`, `installed`, `sides`), `AddDrive`, `PostEvent(diskEvt, drvNum)`, `DrvSts` (Status `csCode = 8`), `kReturnFormatList` (Status `csCode = 6`), `kEject` (Control `csCode = 7`), `kDriveIcon` (Control `csCode = 21`), `kMediaIcon` (Control `csCode = 22`), and `kDriveInfo` (Control `csCode = 23`).

2. **Apple Computer, Inc., *AppleCD SC Developer's Guide* & *Technical Note DV 22: CD-ROM Driver Calls* (public Apple developer documentation)**
   - Standard Apple CD-ROM `Control`/`Status` `csCode` numbers and parameter block layouts: `csReadTOC` (96, types 1/2/3 in BCD MSF), `csReadQ` (97), `csReadHeader` (98), `csAudioStatus` (104), `csGetSpindleSpeed` (111), `csWhoIsThere` (128), `csSetDiscMode` (129), and `csGetDiscMode` (130).

3. **Apple Computer, Inc., *Designing PCI Cards and Drivers for Power Macintosh Computers* & *DriverGestalt* Technotes (public Apple developer documentation)**
   - Status `csCode = 43` (`kDriverGestalt`) selectors: `'vers'` (`kdgVersion`), `'devt'` (`kdgDeviceType` returning `'cdrm'` / `kdgCDType`), `'mtyp'` (`kdgMediaType` returning `'cdrm'`), `'intf'` (`kdgInterface`), `'sync'` (`kdgSync`), `'boot'` (`kdgBoot`), `'wide'` (`kdgWide`), and `'purg'` (`kdgPurge`).

4. **Apple Computer, Inc., *Inside Macintosh: Networking with Open Transport* (1997) & *MacTCP Programmer's Guide* (1993)**
   - Open Transport UDP endpoints (`kUDPName`, `OTOpenEndpoint`, `OTSndUData`, `OTRcvUData`) and MacTCP `.IPP` driver UDP calls (`UDPCreate`, `UDPSend`, `UDPRead`, `UDPRelease`).

5. **Michael Brutman, *mTCP NetDrive Protocol Notes* (public specification, http://www.brutman.com/mTCP/Netdrive_protocol) & LanDisc `internal/netdrive/protocol.go`**
   - UDP port 2002 little-endian wire format for protocol versions 2 and 3 (`opConnect`, `opDisconnect`, `opRead`, `clientType = 2` optical device, 512-byte blocks up to 1024 bytes per packet) and LanDisc v0.4.0's optional `opMediaStatus = 9` extension.

6. **Retro68 Open-Source Toolchain** (https://github.com/autc04/Retro68)
   - Used for cross-compiling 68k Classic Mac OS binaries and `DRVR` resources.

7. **Apple Computer, Inc., *Inside Macintosh: Files* and *Inside Macintosh: Devices***
   - Positioning modes in `ioPosMode` and the Device Manager parameter block. Retro68's public Multiverse interface headers were also used for interface definitions.

## Clean-Room Statement

No disassembly, reverse engineering, or source code from Apple's `.AppleCD` / `Apple CD/DVD Driver`, Roxio/Adaptec Toast CD Reader, Disk Copy, or mTCP was consulted or used. All code, icons, and documentation in this directory were written from scratch from the public specifications listed above.

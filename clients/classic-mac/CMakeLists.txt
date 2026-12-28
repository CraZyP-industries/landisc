cmake_minimum_required(VERSION 3.9)
project(LanDiscClassic C)

# Retro68: build one architecture per toolchain file.
#   68k: -DCMAKE_TOOLCHAIN_FILE=<retro68>/toolchain/m68k-apple-macos/cmake/retro68.toolchain.cmake
#   PPC: -DCMAKE_TOOLCHAIN_FILE=<retro68>/toolchain/powerpc-apple-macos/cmake/retroppc.toolchain.cmake
# add_application comes from Retro68 and links the Toolbox, compiles the .r file
# with Rez, and writes a MacBinary / disk image application.

set(CMAKE_C_STANDARD 99)

add_application(LanDiscClassic
    landisc.c
    net_transport.c
    net_ot.c
    net_mactcp.c
    http_client.c
    landisc.r
    TYPE "APPL"
    CREATOR "LnDs"
)

target_compile_options(LanDiscClassic PRIVATE -Wall -ffunction-sections -fdata-sections)
target_link_options(LanDiscClassic PRIVATE -Wl,--gc-sections)

if(CMAKE_SYSTEM_NAME STREQUAL "Retro68")
    target_link_libraries(LanDiscClassic PRIVATE OpenTptInet OpenTransport OpenTransportApp)
elseif(CMAKE_SYSTEM_NAME STREQUAL "RetroPPC")
    target_link_libraries(LanDiscClassic PRIVATE OpenTransportAppPPC OpenTransportLib OpenTptInetPPC OpenTptInternetLib)
endif()

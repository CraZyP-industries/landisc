cmake_minimum_required(VERSION 3.9)
project(LanDiscCD C ASM)

include(CheckIncludeFile)
check_include_file("OpenTransport.h" HAVE_OPENTRANSPORT_H)

set(CMAKE_C_STANDARD 99)

add_application(LanDiscCD
    loader_main.c
    drvr_main.c
    cd_core.c
    nd_proto.c
    udp_ot.c
    udp_mactcp.c
    landisccd.r
    TYPE "APPL"
    CREATOR "LnCD"
)

target_compile_options(LanDiscCD PRIVATE -Wall -Wextra -ffunction-sections -fdata-sections)
target_link_options(LanDiscCD PRIVATE -Wl,--gc-sections)

if(HAVE_OPENTRANSPORT_H)
    target_compile_definitions(LanDiscCD PRIVATE HAVE_OPENTRANSPORT_H=1)
    if(CMAKE_SYSTEM_NAME STREQUAL "Retro68")
        target_link_libraries(LanDiscCD PRIVATE OpenTptInet OpenTransport OpenTransportApp)
    elseif(CMAKE_SYSTEM_NAME STREQUAL "RetroPPC")
        target_link_libraries(LanDiscCD PRIVATE OpenTransportAppPPC OpenTransportLib OpenTptInetPPC OpenTptInternetLib)
    endif()
endif()

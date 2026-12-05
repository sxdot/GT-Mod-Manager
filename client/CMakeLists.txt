cmake_minimum_required(VERSION 3.21)
project(GTModManager VERSION 0.3.0 LANGUAGES CXX)

find_package(Qt6 6.4 REQUIRED COMPONENTS Widgets Network)

add_library(gtmodmanager_ui STATIC mainwindow.cpp mainwindow.h theme.h installerclient.cpp installerclient.h gameprofiles.cpp gameprofiles.h updater.cpp updater.h)
target_compile_features(gtmodmanager_ui PUBLIC cxx_std_17)
target_link_libraries(gtmodmanager_ui PUBLIC Qt6::Widgets Qt6::Network)
target_include_directories(gtmodmanager_ui PUBLIC .)

qt_add_executable(gtmodmanager WIN32 main.cpp)
target_link_libraries(gtmodmanager PRIVATE gtmodmanager_ui)
target_compile_definitions(gtmodmanager PRIVATE GTMODMANAGER_VERSION="${PROJECT_VERSION}")

include(CTest)
if(BUILD_TESTING)
    qt_add_executable(desktop_smoke tests/smoke.cpp)
    target_link_libraries(desktop_smoke PRIVATE gtmodmanager_ui)
    add_test(NAME desktop_smoke COMMAND desktop_smoke)
    set_tests_properties(desktop_smoke PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
endif()

get_filename_component(repository_root ".." ABSOLUTE BASE_DIR "${CMAKE_CURRENT_SOURCE_DIR}")
if(EXISTS "${repository_root}/server/cmd/gtmodinstall/main.go")
    find_program(GO_EXECUTABLE go REQUIRED)
    file(GLOB installer_sources CONFIGURE_DEPENDS
        "${repository_root}/server/cmd/gtmodinstall/*.go"
        "${repository_root}/server/internal/installer/*.go"
        "${repository_root}/server/internal/archive/*.go")
    set(installer_binary "${CMAKE_CURRENT_BINARY_DIR}/gtmodinstall${CMAKE_EXECUTABLE_SUFFIX}")
    add_custom_command(OUTPUT "${installer_binary}"
        COMMAND "${CMAKE_COMMAND}" -E env GOMAXPROCS=2 CGO_ENABLED=0 "${GO_EXECUTABLE}"
            build -p 1 -trimpath -o "${installer_binary}" ./server/cmd/gtmodinstall
        WORKING_DIRECTORY "${repository_root}"
        DEPENDS ${installer_sources} "${repository_root}/go.mod" "${repository_root}/go.sum"
        VERBATIM)
    add_custom_target(installer_helper DEPENDS "${installer_binary}")
    add_dependencies(gtmodmanager installer_helper)
    if(TARGET desktop_smoke)
        add_dependencies(desktop_smoke installer_helper)
        target_compile_definitions(desktop_smoke PRIVATE TEST_INSTALLER)
    endif()
endif()

# gtcarport (converter/): installs GT4 Revisited car mods into GT3 Revisited. It is built against GT4 Revisited's own
# source, unchanged (its engine library and the GT3 Revisited engine inside it), through converter/gtcarport.cmake.
# GTMM_GT4R_SOURCE: a GT4 Revisited checkout with its engine/gt3r submodule; otherwise the tested commit is fetched.
option(GTMM_BUILD_CARPORT "Build the gtcarport car converter" ON)
set(GTMM_GT4R_SOURCE "" CACHE PATH "GT4 Revisited checkout for gtcarport (empty: fetch the tested commit)")
set(GTMM_GT4R_COMMIT 3a2c9c1d10e81a04f49e978b7206038d38d68534 CACHE STRING "GT4 Revisited commit gtcarport is tested with")
if(GTMM_BUILD_CARPORT)
    include(ExternalProject)
    set(carport_dir "${repository_root}/converter")
    set(carport_binary "${CMAKE_CURRENT_BINARY_DIR}/gtcarport${CMAKE_EXECUTABLE_SUFFIX}")
    if(GTMM_GT4R_SOURCE)
        set(carport_source SOURCE_DIR "${GTMM_GT4R_SOURCE}")
    else()
        set(carport_source GIT_REPOSITORY https://github.com/matt-pulsipher/GT4-revisited.git
            GIT_TAG ${GTMM_GT4R_COMMIT} GIT_SUBMODULES engine/gt3r GIT_SHALLOW FALSE)
    endif()
    # A cross build for Windows (MinGW) builds the converter with the same compilers, SDL built from source and the
    # runtime linked in, so gtcarport.exe runs on its own.
    set(carport_cross)
    if(CMAKE_CROSSCOMPILING AND WIN32 AND NOT MSVC)
        string(REGEX REPLACE "g\\+\\+" "gcc" carport_c_compiler "${CMAKE_CXX_COMPILER}")
        set(carport_cross -DCMAKE_SYSTEM_NAME=Windows -DCMAKE_SYSTEM_PROCESSOR=x86_64
            -DCMAKE_C_COMPILER=${carport_c_compiler} -DCMAKE_CXX_COMPILER=${CMAKE_CXX_COMPILER}
            -DCMAKE_RC_COMPILER=${CMAKE_RC_COMPILER} -DCMAKE_FIND_ROOT_PATH=/usr/x86_64-w64-mingw32
            -DCMAKE_FIND_ROOT_PATH_MODE_PROGRAM=NEVER -DCMAKE_FIND_ROOT_PATH_MODE_LIBRARY=ONLY
            -DCMAKE_FIND_ROOT_PATH_MODE_INCLUDE=ONLY -DCMAKE_FIND_ROOT_PATH_MODE_PACKAGE=ONLY -DGT3R_FETCH_SDL=ON
            "-DCMAKE_EXE_LINKER_FLAGS=-static -static-libgcc -static-libstdc++")
    endif()
    # The converter opens no window: SDL, when built from source on Linux, needs no X11 or Wayland libraries.
    if(UNIX AND NOT APPLE)
        list(APPEND carport_cross -DSDL_UNIX_CONSOLE_BUILD=ON)
    endif()
    ExternalProject_Add(gtcarport_build
        ${carport_source}
        BINARY_DIR "${CMAKE_CURRENT_BINARY_DIR}/gtcarport-build"
        CMAKE_ARGS -DCMAKE_BUILD_TYPE=Release -DGT4R_BUILD_TOOLS=OFF -DGT4R_BUILD_TESTS=OFF
                   -DCMAKE_PROJECT_GT4Revisited_INCLUDE=${carport_dir}/gtcarport.cmake ${carport_cross}
        BUILD_COMMAND ${CMAKE_COMMAND} --build <BINARY_DIR> --config Release --target gtcarport
        INSTALL_COMMAND ${CMAKE_COMMAND} -E copy <BINARY_DIR>/gtcarport${CMAKE_EXECUTABLE_SUFFIX} "${carport_binary}"
        UPDATE_COMMAND ""
        BUILD_ALWAYS TRUE
        BUILD_BYPRODUCTS "${carport_binary}")
    add_dependencies(gtmodmanager gtcarport_build)
endif()

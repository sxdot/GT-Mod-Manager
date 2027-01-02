cmake_minimum_required(VERSION 3.21)
project(GTModManager VERSION 1.10.0 LANGUAGES CXX)
set(GTMM_DISPLAY_VERSION "1.10")

find_package(Qt6 6.4 REQUIRED COMPONENTS Widgets Network)
get_filename_component(repository_root ".." ABSOLUTE BASE_DIR "${CMAKE_CURRENT_SOURCE_DIR}")

add_library(gtmodmanager_ui STATIC accountpanel.cpp accountpanel.h uploadbody.h mainwindow.cpp mainwindow.h carfile.cpp carfile.h modcheck.cpp modcheck.h carpages.cpp carpages.h theme.h installerclient.cpp installerclient.h gameprofiles.cpp gameprofiles.h modsmove.cpp modsmove.h updater.cpp updater.h)
target_compile_features(gtmodmanager_ui PUBLIC cxx_std_17)
target_link_libraries(gtmodmanager_ui PUBLIC Qt6::Widgets Qt6::Network)
target_include_directories(gtmodmanager_ui PUBLIC .)

qt_add_executable(gtmodmanager WIN32 MACOSX_BUNDLE main.cpp)
if(APPLE)
    # The bundle's helpers (gtmodinstall, gtcarport) go next to the executable in Contents/MacOS (InstallerClient::bundled).
    set_target_properties(gtmodmanager PROPERTIES
        OUTPUT_NAME "GT Mod Manager"
        MACOSX_BUNDLE_GUI_IDENTIFIER org.gtmods.manager
        MACOSX_BUNDLE_BUNDLE_NAME "GT Mod Manager"
        MACOSX_BUNDLE_BUNDLE_VERSION "${PROJECT_VERSION}"
        MACOSX_BUNDLE_SHORT_VERSION_STRING "${GTMM_DISPLAY_VERSION}")
endif()
target_link_libraries(gtmodmanager PRIVATE gtmodmanager_ui)
target_compile_definitions(gtmodmanager PRIVATE GTMODMANAGER_VERSION="${GTMM_DISPLAY_VERSION}")

if(ANDROID)
    # The mod installer runs in the app as a library (server/cmd/gtmodinstall-android), built by Go with the NDK's
    # compiler for this ABI, and reaches the game's folder through its documents provider (android/src).
    find_package(Qt6 REQUIRED COMPONENTS CorePrivate)
    find_program(GO_EXECUTABLE go REQUIRED)
    # HTTPS needs OpenSSL, which Android does not offer apps: KDAB's prebuilt libraries (github.com/KDAB/android_openssl).
    set(GTMM_ANDROID_OPENSSL "$ENV{HOME}/Android/android_openssl" CACHE PATH "A checkout of KDAB/android_openssl")
    if(NOT EXISTS "${GTMM_ANDROID_OPENSSL}/android_openssl.cmake")
        message(FATAL_ERROR "Set GTMM_ANDROID_OPENSSL to a checkout of https://github.com/KDAB/android_openssl")
    endif()
    include("${GTMM_ANDROID_OPENSSL}/android_openssl.cmake")
    if(ANDROID_ABI STREQUAL "arm64-v8a")
        set(go_arch arm64)
        set(go_target aarch64-linux-android${ANDROID_PLATFORM_LEVEL})
    elseif(ANDROID_ABI STREQUAL "x86_64")
        set(go_arch amd64)
        set(go_target x86_64-linux-android${ANDROID_PLATFORM_LEVEL})
    else()
        message(FATAL_ERROR "GT Mod Manager for Android builds for arm64-v8a and x86_64, not ${ANDROID_ABI}")
    endif()
    file(GLOB android_installer_sources CONFIGURE_DEPENDS
        "${repository_root}/server/cmd/gtmodinstall-android/*"
        "${repository_root}/server/internal/installer/*.go"
        "${repository_root}/server/internal/archive/*.go"
        "${repository_root}/server/internal/pcsx2/*.go")
    set(android_installer "${CMAKE_CURRENT_BINARY_DIR}/libgtmodinstall_${ANDROID_ABI}.so")
    add_custom_command(OUTPUT "${android_installer}"
        COMMAND "${CMAKE_COMMAND}" -E env GOOS=android GOARCH=${go_arch} CGO_ENABLED=1
            "CC=${CMAKE_C_COMPILER} --target=${go_target}" "${GO_EXECUTABLE}"
            build -trimpath -buildmode=c-shared -ldflags=-s -o "${android_installer}" ./server/cmd/gtmodinstall-android
        WORKING_DIRECTORY "${repository_root}"
        DEPENDS ${android_installer_sources} "${repository_root}/go.mod" "${repository_root}/go.sum"
        VERBATIM)
    add_custom_target(android_installer DEPENDS "${android_installer}")
    add_library(gtmodinstall SHARED IMPORTED)
    set_target_properties(gtmodinstall PROPERTIES IMPORTED_LOCATION "${android_installer}" IMPORTED_NO_SONAME TRUE)
    add_dependencies(gtmodinstall android_installer)
    target_include_directories(gtmodmanager_ui PRIVATE "${repository_root}/server/cmd/gtmodinstall-android")
    target_link_libraries(gtmodmanager_ui PUBLIC gtmodinstall Qt6::CorePrivate)
    add_dependencies(gtmodmanager_ui android_installer)
    set_target_properties(gtmodmanager PROPERTIES
        QT_ANDROID_PACKAGE_SOURCE_DIR "${CMAKE_CURRENT_SOURCE_DIR}/android"
        QT_ANDROID_EXTRA_LIBS "${android_installer};${_OPENSSL_EXTRA_LIBS_PATHS}"
        QT_ANDROID_PACKAGE_NAME org.gtmods.manager
        QT_ANDROID_APP_NAME "GT Mod Manager"
        QT_ANDROID_VERSION_NAME "${GTMM_DISPLAY_VERSION}"
        QT_ANDROID_VERSION_CODE 1100
        QT_ANDROID_MIN_SDK_VERSION 28
        QT_ANDROID_TARGET_SDK_VERSION 36)
endif()

include(CTest)
if(BUILD_TESTING)
    qt_add_executable(account_smoke tests/account_smoke.cpp)
    target_link_libraries(account_smoke PRIVATE gtmodmanager_ui)
    add_test(NAME account_smoke COMMAND account_smoke)
    set_tests_properties(account_smoke PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 20)
    qt_add_executable(carfile_test tests/carfile.cpp)
    target_link_libraries(carfile_test PRIVATE gtmodmanager_ui)
    add_test(NAME carfile_test COMMAND carfile_test)
    set_tests_properties(carfile_test PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
    qt_add_executable(modsmove_test tests/modsmove.cpp)
    target_link_libraries(modsmove_test PRIVATE gtmodmanager_ui)
    add_test(NAME modsmove_test COMMAND modsmove_test)
    set_tests_properties(modsmove_test PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
    qt_add_executable(desktop_smoke tests/smoke.cpp)
    target_link_libraries(desktop_smoke PRIVATE gtmodmanager_ui)
    add_test(NAME desktop_smoke COMMAND desktop_smoke)
    set_tests_properties(desktop_smoke PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
endif()

if(NOT ANDROID AND EXISTS "${repository_root}/server/cmd/gtmodinstall/main.go")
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
set(GTMM_GT4R_COMMIT 83b0a3afaa743c39259efdb595e6934ae4eabf09 CACHE STRING "GT4 Revisited commit gtcarport is tested with")
if(GTMM_BUILD_CARPORT)
    include(ExternalProject)
    set(carport_dir "${repository_root}/converter")
    set(carport_binary "${CMAKE_CURRENT_BINARY_DIR}/gtcarport${CMAKE_EXECUTABLE_SUFFIX}")
    set(carport_built "<BINARY_DIR>/gtcarport${CMAKE_EXECUTABLE_SUFFIX}")
    get_property(carport_multi_config GLOBAL PROPERTY GENERATOR_IS_MULTI_CONFIG)
    if(carport_multi_config)
        # Visual Studio and Xcode put the Release build in its own folder.
        set(carport_built "<BINARY_DIR>/Release/gtcarport${CMAKE_EXECUTABLE_SUFFIX}")
    endif()
    if(ANDROID)
        # Android: libgtcarport.so, packed into the APK and called by the app (installerclient.cpp).
        set(carport_binary "${CMAKE_CURRENT_BINARY_DIR}/gtcarport-${ANDROID_ABI}/libgtcarport.so")
        set(carport_built "<BINARY_DIR>/libgtcarport.so")
    endif()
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
    if(ANDROID)
        set(carport_cross "-DCMAKE_TOOLCHAIN_FILE=${ANDROID_NDK}/build/cmake/android.toolchain.cmake"
            -DANDROID_ABI=${ANDROID_ABI} -DANDROID_PLATFORM=android-${ANDROID_PLATFORM_LEVEL} -DANDROID_STL=c++_shared
            -DGT3R_FETCH_SDL=ON)
    endif()
    # The converter opens no window: SDL, when built from source on Linux, needs no X11 or Wayland libraries.
    if(UNIX AND NOT APPLE AND NOT ANDROID)
        list(APPEND carport_cross -DSDL_UNIX_CONSOLE_BUILD=ON)
    endif()
    ExternalProject_Add(gtcarport_build
        ${carport_source}
        BINARY_DIR "${CMAKE_CURRENT_BINARY_DIR}/gtcarport-build"
        CMAKE_ARGS -DCMAKE_BUILD_TYPE=Release -DGT4R_BUILD_TOOLS=OFF -DGT4R_BUILD_TESTS=OFF
                   -DCMAKE_PROJECT_GT4Revisited_INCLUDE=${carport_dir}/gtcarport.cmake ${carport_cross}
        BUILD_COMMAND ${CMAKE_COMMAND} --build <BINARY_DIR> --config Release --target gtcarport
        INSTALL_COMMAND ${CMAKE_COMMAND} -E copy "${carport_built}" "${carport_binary}"
        UPDATE_COMMAND ""
        BUILD_ALWAYS TRUE
        BUILD_BYPRODUCTS "${carport_binary}")
    add_dependencies(gtmodmanager gtcarport_build)
    if(ANDROID)
        get_target_property(android_extra_libs gtmodmanager QT_ANDROID_EXTRA_LIBS)
        set_target_properties(gtmodmanager PROPERTIES QT_ANDROID_EXTRA_LIBS "${android_extra_libs};${carport_binary}")
        target_compile_definitions(gtmodmanager_ui PRIVATE GTMM_ANDROID_CARPORT)
    endif()
endif()

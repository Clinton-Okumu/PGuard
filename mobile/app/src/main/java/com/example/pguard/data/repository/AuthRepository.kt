package com.example.pguard.data.repository

import android.os.Build
import com.example.pguard.core.common.runSuspendCatching
import com.example.pguard.core.datastore.AuthDataStore
import com.example.pguard.core.network.api.AuthApiService
import com.example.pguard.core.network.model.GoogleAuthRequest
import com.example.pguard.core.network.model.LogoutRequest
import com.example.pguard.core.network.model.RefreshTokenRequest
import com.example.pguard.core.network.model.UserDto
import org.json.JSONObject
import retrofit2.HttpException
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.firstOrNull

class AuthRepository(
    private val authApiService: AuthApiService,
    private val authDataStore: AuthDataStore
) {

    val currentUser: Flow<UserDto?> = authDataStore.userFlow
    val isLoggedIn: Flow<Boolean> = authDataStore.isLoggedInFlow
    val accessToken: Flow<String?> = authDataStore.accessTokenFlow

    private fun extractErrorMessage(error: Throwable): String {
        if (error is HttpException) {
            val errorBody = error.response()?.errorBody()?.string()
            if (!errorBody.isNullOrBlank()) {
                try {
                    val json = JSONObject(errorBody)
                    val message = json.optString("error").trim()
                    if (message.isNotEmpty()) return message
                } catch (_: Exception) {}
            }
            return when (error.code()) {
                401 -> "Authentication failed. Please try signing in again."
                429 -> "Too many sign-in attempts. Please wait a moment and try again."
                in 500..599 -> "Server error. Please try again shortly."
                else -> "Request failed (HTTP ${error.code()})"
            }
        }
        return error.localizedMessage ?: "Failed to authenticate with backend"
    }

    suspend fun authenticateWithGoogle(
        idToken: String,
        deviceInfo: String = "${Build.MANUFACTURER} ${Build.MODEL} (Android ${Build.VERSION.RELEASE})"
    ): Result<UserDto> {
        return runSuspendCatching {
            val response = try {
                authApiService.authenticateWithGoogle(
                    GoogleAuthRequest(
                        idToken = idToken,
                        deviceInfo = deviceInfo
                    )
                )
            } catch (e: HttpException) {
                throw IllegalStateException(extractErrorMessage(e), e)
            }
            authDataStore.saveSession(
                accessToken = response.accessToken,
                refreshToken = response.refreshToken,
                user = response.user
            )
            response.user
        }
    }

    suspend fun refreshToken(): Result<Unit> {
        return runSuspendCatching {
            val currentRefreshToken = authDataStore.refreshTokenFlow.firstOrNull()
                ?: throw IllegalStateException("No refresh token available")

            val response = authApiService.refreshToken(
                RefreshTokenRequest(
                    refreshToken = currentRefreshToken,
                    deviceInfo = "${Build.MANUFACTURER} ${Build.MODEL}"
                )
            )
            authDataStore.updateTokens(
                accessToken = response.accessToken,
                refreshToken = response.refreshToken
            )
        }
    }

    suspend fun logout(): Result<Unit> {
        return runSuspendCatching {
            val currentRefreshToken = authDataStore.refreshTokenFlow.firstOrNull()
            if (!currentRefreshToken.isNullOrBlank()) {
                runSuspendCatching {
                    authApiService.logout(LogoutRequest(currentRefreshToken))
                }
            }
            authDataStore.clearSession()
        }
    }
}

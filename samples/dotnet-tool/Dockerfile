# Greenroom's .NET reference tool, built on LtiAdvantage. Build from the repository root:
#   docker build -f samples/dotnet-tool/Dockerfile -t greenroom-dotnet-tool .
FROM mcr.microsoft.com/dotnet/sdk:10.0 AS build
WORKDIR /src
COPY samples/dotnet-tool/ ./
RUN dotnet publish DotnetTool.csproj -c Release -o /out

FROM mcr.microsoft.com/dotnet/aspnet:10.0
WORKDIR /app
COPY --from=build /out ./
ENV ASPNETCORE_URLS=http://+:3000
EXPOSE 3000
ENTRYPOINT ["dotnet", "DotnetTool.dll"]
